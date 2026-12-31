package gateway

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/payhex/payhex/backend/internal/kit"
	"github.com/payhex/payhex/backend/internal/store"
)

const webhookRotationGraceWindow = 24 * time.Hour

func validateBrand(name, accent, logo string) error {
	if utf8.RuneCountInString(name) > 80 {
		return kit.BadRequest("invalid_brand_name", "Brand name must be at most 80 characters", "brand_name")
	}
	switch accent {
	case "graphite", "blue", "indigo":
	default:
		return kit.BadRequest("invalid_brand_accent", "Choose graphite, blue or indigo", "brand_accent")
	}
	if logo != "" {
		if len(logo) > 512 {
			return kit.BadRequest("invalid_brand_logo_url", "Brand logo URL must be at most 512 characters", "brand_logo_url")
		}
		u, err := url.Parse(logo)
		if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil {
			return kit.BadRequest("invalid_brand_logo_url", "Enter an HTTPS image URL without credentials", "brand_logo_url")
		}
	}
	return nil
}

type CreateAppInput struct {
	Name                   string
	BrandName              string
	BrandAccent            string
	BrandLogoURL           string
	HostedCheckoutEnabled  bool
	WebhookURL             string
	IPAllowlist            []string
	MinDepositMicroUSD     int64
	OrderToleranceMicroUSD int64
	AutoRotateOnQuarantine bool
}

type UpdateAppInput struct {
	Name                   *string
	BrandName              *string
	BrandAccent            *string
	BrandLogoURL           *string
	HostedCheckoutEnabled  *bool
	WebhookURL             *string
	IPAllowlist            *[]string
	MinDepositMicroUSD     *int64
	OrderToleranceMicroUSD *int64
	AutoRotateOnQuarantine *bool
	Status                 *string
}

func toApplicationView(a store.Application) ApplicationView {
	graceActive := false
	if strings.TrimSpace(a.PrevWebhookSecretEnc) != "" && a.PrevWebhookSecretExpiresAt != nil {
		if exp, err := time.Parse(time.RFC3339, *a.PrevWebhookSecretExpiresAt); err == nil && time.Now().UTC().Before(exp) {
			graceActive = true
		}
	}
	return ApplicationView{
		ID:                         a.ID,
		AppHashHex:                 a.AppHashHex,
		Name:                       a.Name,
		BrandName:                  a.BrandName,
		BrandAccent:                a.BrandAccent,
		BrandLogoURL:               a.BrandLogoUrl,
		HostedCheckoutEnabled:      a.HostedCheckoutEnabled == 1,
		APIKeyPrefix:               a.ApiKeyPrefix,
		WebhookURL:                 a.WebhookUrl,
		WebhookRotationGraceActive: graceActive,
		IPAllowlist:                ParseIPAllowlist(a.IpAllowlistJson),
		MinDepositMicroUSD:         a.MinDepositMicroUsd,
		MinDepositUSD:              kit.FormatMicroUSD(a.MinDepositMicroUsd),
		OrderToleranceMicroUSD:     a.OrderToleranceMicroUsd,
		OrderToleranceUSD:          kit.FormatMicroUSD(a.OrderToleranceMicroUsd),
		AutoRotateOnQuarantine:     a.AutoRotateOnQuarantine == 1,
		Status:                     a.Status,
		CreatedAt:                  a.CreatedAt,
		UpdatedAt:                  a.UpdatedAt,
	}
}

func (s *Service) CreateApp(ctx context.Context, actor, clientIP string, in CreateAppInput) (CreatedApp, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return CreatedApp{}, kit.BadRequest("invalid_name", "Application name is required", "name")
	}
	if err := kit.ValidateWebhookURL(in.WebhookURL, s.cfg.DevMode); err != nil {
		return CreatedApp{}, kit.BadRequest("invalid_webhook_url", err.Error(), "webhook_url")
	}
	if err := kit.ValidateIPAllowlist(in.IPAllowlist); err != nil {
		return CreatedApp{}, kit.BadRequest("invalid_ip_allowlist", err.Error(), "ip_allowlist")
	}
	if in.MinDepositMicroUSD < 0 {
		return CreatedApp{}, kit.BadRequest("invalid_min_deposit", "min_deposit_micro_usd must be >= 0", "min_deposit_micro_usd")
	}
	if in.OrderToleranceMicroUSD < 0 {
		return CreatedApp{}, kit.BadRequest("invalid_tolerance", "order_tolerance_micro_usd must be >= 0", "order_tolerance_micro_usd")
	}

	rawKey, keyHash, err := kit.NewAPIKey()
	if err != nil {
		return CreatedApp{}, err
	}
	whSecret, err := kit.NewWebhookSecret()
	if err != nil {
		return CreatedApp{}, err
	}
	appID := kit.NewID("app")
	whEnc, err := kit.EncryptEnvelope(s.cfg.MasterKeyBytes, "app:webhook_secret:"+appID, whSecret)
	if err != nil {
		return CreatedApp{}, fmt.Errorf("encrypt webhook secret: %w", err)
	}

	allowJSON := "[]"
	if len(in.IPAllowlist) > 0 {
		b, _ := json.Marshal(in.IPAllowlist)
		allowJSON = string(b)
	}
	brandName := strings.TrimSpace(in.BrandName)
	accent := strings.TrimSpace(in.BrandAccent)
	if accent == "" {
		accent = "graphite"
	}
	if err := validateBrand(brandName, accent, strings.TrimSpace(in.BrandLogoURL)); err != nil {
		return CreatedApp{}, err
	}
	now := kit.NowUTC()
	var created store.Application
	err = s.store.WithinTx(ctx, func(txCtx context.Context) error {
		q := s.store.Write(txCtx)
		if err := q.CreateApplication(txCtx, store.CreateApplicationParams{
			ID:                     appID,
			AppHashHex:             kit.AppHashHex(appID),
			Name:                   name,
			BrandName:              brandName,
			BrandAccent:            accent,
			BrandLogoUrl:           strings.TrimSpace(in.BrandLogoURL),
			HostedCheckoutEnabled:  b2i(in.HostedCheckoutEnabled),
			ApiKeyHash:             keyHash,
			ApiKeyPrefix:           rawKey[:14],
			WebhookUrl:             strings.TrimSpace(in.WebhookURL),
			WebhookSecretEnc:       whEnc,
			IpAllowlistJson:        allowJSON,
			MinDepositMicroUsd:     in.MinDepositMicroUSD,
			OrderToleranceMicroUsd: in.OrderToleranceMicroUSD,
			AutoRotateOnQuarantine: b2i(in.AutoRotateOnQuarantine),
			Status:                 "active",
			CreatedAt:              now,
			UpdatedAt:              now,
		}); err != nil {
			return err
		}
		if err := s.store.AppendAudit(txCtx, actor, "apps.create", "application", appID, map[string]any{
			"name":            name,
			"hosted_checkout": in.HostedCheckoutEnabled,
		}, clientIP); err != nil {
			return err
		}
		var gErr error
		created, gErr = q.GetApplicationByID(txCtx, appID)
		return gErr
	})
	if err != nil {
		return CreatedApp{}, err
	}
	return CreatedApp{App: toApplicationView(created), APIKey: rawKey, WebhookSecret: whSecret}, nil
}

func (s *Service) UpdateApp(ctx context.Context, actor, clientIP, appID string, in UpdateAppInput) (ApplicationView, error) {
	var updated store.Application
	err := s.store.WithinTx(ctx, func(txCtx context.Context) error {
		q := s.store.Write(txCtx)
		cur, err := q.GetApplicationByID(txCtx, appID)
		if err != nil {
			if store.IsNotFound(err) {
				return kit.NotFound("Application not found")
			}
			return err
		}
		if in.Name != nil {
			n := strings.TrimSpace(*in.Name)
			if n == "" {
				return kit.BadRequest("invalid_name", "Application name cannot be empty", "name")
			}
			cur.Name = n
		}
		if in.BrandName != nil {
			cur.BrandName = strings.TrimSpace(*in.BrandName)
		}
		if in.BrandLogoURL != nil {
			cur.BrandLogoUrl = strings.TrimSpace(*in.BrandLogoURL)
		}
		if in.BrandAccent != nil {
			cur.BrandAccent = strings.TrimSpace(*in.BrandAccent)
		}
		if in.BrandName != nil || in.BrandAccent != nil || in.BrandLogoURL != nil {
			if err := validateBrand(cur.BrandName, cur.BrandAccent, cur.BrandLogoUrl); err != nil {
				return err
			}
		}
		if in.HostedCheckoutEnabled != nil {
			cur.HostedCheckoutEnabled = b2i(*in.HostedCheckoutEnabled)
		}
		if in.WebhookURL != nil {
			if err := kit.ValidateWebhookURL(*in.WebhookURL, s.cfg.DevMode); err != nil {
				return kit.BadRequest("invalid_webhook_url", err.Error(), "webhook_url")
			}
			cur.WebhookUrl = strings.TrimSpace(*in.WebhookURL)
		}
		if in.IPAllowlist != nil {
			if err := kit.ValidateIPAllowlist(*in.IPAllowlist); err != nil {
				return kit.BadRequest("invalid_ip_allowlist", err.Error(), "ip_allowlist")
			}
			b, _ := json.Marshal(*in.IPAllowlist)
			cur.IpAllowlistJson = string(b)
		}
		if in.MinDepositMicroUSD != nil {
			if *in.MinDepositMicroUSD < 0 {
				return kit.BadRequest("invalid_min_deposit", "min_deposit_micro_usd must be >= 0")
			}
			cur.MinDepositMicroUsd = *in.MinDepositMicroUSD
		}
		if in.OrderToleranceMicroUSD != nil {
			if *in.OrderToleranceMicroUSD < 0 {
				return kit.BadRequest("invalid_tolerance", "order_tolerance_micro_usd must be >= 0")
			}
			cur.OrderToleranceMicroUsd = *in.OrderToleranceMicroUSD
		}
		if in.AutoRotateOnQuarantine != nil {
			cur.AutoRotateOnQuarantine = b2i(*in.AutoRotateOnQuarantine)
		}
		if in.Status != nil {
			st := strings.ToLower(strings.TrimSpace(*in.Status))
			if st != "active" && st != "disabled" {
				return kit.BadRequest("invalid_status", "status must be active or disabled", "status")
			}
			cur.Status = st
		}
		now := kit.NowUTC()
		if err := q.UpdateApplication(txCtx, store.UpdateApplicationParams{
			Name:                   cur.Name,
			BrandName:              cur.BrandName,
			BrandAccent:            cur.BrandAccent,
			BrandLogoUrl:           cur.BrandLogoUrl,
			HostedCheckoutEnabled:  cur.HostedCheckoutEnabled,
			WebhookUrl:             cur.WebhookUrl,
			IpAllowlistJson:        cur.IpAllowlistJson,
			MinDepositMicroUsd:     cur.MinDepositMicroUsd,
			OrderToleranceMicroUsd: cur.OrderToleranceMicroUsd,
			AutoRotateOnQuarantine: cur.AutoRotateOnQuarantine,
			Status:                 cur.Status,
			UpdatedAt:              now,
			ID:                     cur.ID,
		}); err != nil {
			return err
		}
		if err := s.store.AppendAudit(txCtx, actor, "apps.update", "application", cur.ID, map[string]any{
			"status":          cur.Status,
			"hosted_checkout": cur.HostedCheckoutEnabled == 1,
		}, clientIP); err != nil {
			return err
		}
		updated, err = q.GetApplicationByID(txCtx, cur.ID)
		return err
	})
	if err != nil {
		return ApplicationView{}, err
	}
	return toApplicationView(updated), nil
}

func (s *Service) RotateAppAPIKey(ctx context.Context, actor, clientIP, appID string) (string, error) {
	rawKey, keyHash, err := kit.NewAPIKey()
	if err != nil {
		return "", err
	}
	err = s.store.WithinTx(ctx, func(txCtx context.Context) error {
		q := s.store.Write(txCtx)
		if _, err := q.GetApplicationByID(txCtx, appID); err != nil {
			if store.IsNotFound(err) {
				return kit.NotFound("Application not found")
			}
			return err
		}
		if err := q.RotateApplicationAPIKey(txCtx, store.RotateApplicationAPIKeyParams{
			ApiKeyHash:   keyHash,
			ApiKeyPrefix: rawKey[:14],
			UpdatedAt:    kit.NowUTC(),
			ID:           appID,
		}); err != nil {
			return err
		}
		return s.store.AppendAudit(txCtx, actor, "apps.rotate_api_key", "application", appID, map[string]any{
			"prefix": rawKey[:14],
		}, clientIP)
	})
	return rawKey, err
}

// RotateAppWebhookSecret rotates an application's webhook secret while keeping the previous
// secret active for 24h (dual Standard Webhooks v1 signatures for zero-downtime key rotation).
func (s *Service) RotateAppWebhookSecret(ctx context.Context, actor, clientIP, appID string) (string, error) {
	whSecret, err := kit.NewWebhookSecret()
	if err != nil {
		return "", err
	}
	whEnc, err := kit.EncryptEnvelope(s.cfg.MasterKeyBytes, "app:webhook_secret:"+appID, whSecret)
	if err != nil {
		return "", err
	}
	nowTime := time.Now().UTC()
	now := nowTime.Format(time.RFC3339)
	graceUntil := nowTime.Add(webhookRotationGraceWindow).Format(time.RFC3339)
	err = s.store.WithinTx(ctx, func(txCtx context.Context) error {
		q := s.store.Write(txCtx)
		if _, err := q.GetApplicationByID(txCtx, appID); err != nil {
			if store.IsNotFound(err) {
				return kit.NotFound("Application not found")
			}
			return err
		}
		if err := q.RotateApplicationWebhookSecret(txCtx, store.RotateApplicationWebhookSecretParams{
			PrevWebhookSecretExpiresAt: &graceUntil,
			WebhookSecretEnc:           whEnc,
			UpdatedAt:                  now,
			ID:                         appID,
		}); err != nil {
			return err
		}
		return s.store.AppendAudit(txCtx, actor, "apps.rotate_webhook_secret", "application", appID, map[string]any{
			"grace_until": graceUntil,
		}, clientIP)
	})
	return whSecret, err
}

func (s *Service) ListApps(ctx context.Context) ([]ApplicationView, error) {
	rows, err := s.store.Read(ctx).ListApplications(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]ApplicationView, 0, len(rows))
	for _, r := range rows {
		out = append(out, toApplicationView(r))
	}
	return out, nil
}

func (s *Service) GetAppByID(ctx context.Context, appID string) (store.Application, error) {
	a, err := s.store.Read(ctx).GetApplicationByID(ctx, appID)
	if store.IsNotFound(err) {
		return store.Application{}, kit.NotFound("Application not found")
	}
	return a, err
}

// ResolveAppVaults returns the read-only on-chain vault destination for each chain from VaultRegistry.
func (s *Service) ResolveAppVaults(ctx context.Context, appID string) ([]AppChainVaultView, error) {
	a, err := s.GetAppByID(ctx, appID)
	if err != nil {
		return nil, err
	}
	if s.evm == nil {
		return []AppChainVaultView{}, nil
	}
	specs := s.evm.SupportedChains()
	out := make([]AppChainVaultView, 0, len(specs))
	for _, spec := range specs {
		dep, ok := s.cfg.DeploymentForChain(spec.Code)
		if !ok {
			continue
		}
		row := AppChainVaultView{
			ChainCode:   spec.Code,
			DisplayName: spec.DisplayName,
		}
		if len(spec.Tokens) > 0 && len(s.cfg.RPCURLsForChain(spec.Code)) > 0 {
			resolved, rErr := s.evm.Vault(ctx, spec.Code, a.AppHashHex, spec.Tokens[0].Contract)
			if rErr == nil && resolved != "" {
				row.VaultAddress = kit.EIP55Checksum(resolved)
				row.IsOverride = !strings.EqualFold(resolved, dep.DefaultVault)
			} else if rErr != nil {
				row.Error = kit.RedactSensitive(rErr.Error())
			}
		}
		if row.VaultAddress != "" && spec.ExplorerBaseURL != "" {
			row.ExplorerURL = strings.TrimRight(spec.ExplorerBaseURL, "/") + "/address/" + row.VaultAddress
		}
		out = append(out, row)
	}
	return out, nil
}

// AuthenticateApp validates a Bearer token, checks active status and CIDR IP allowlist.
func (s *Service) AuthenticateApp(ctx context.Context, rawToken, clientIP string) (store.Application, error) {
	tok := strings.TrimSpace(rawToken)
	if tok == "" {
		return store.Application{}, kit.Unauthorized("missing_api_key", "API key is required")
	}
	a, err := s.store.Read(ctx).GetApplicationByAPIKeyHash(ctx, kit.HashToken(tok))
	if err != nil {
		if store.IsNotFound(err) {
			return store.Application{}, kit.Unauthorized("invalid_api_key", "Invalid API key")
		}
		return store.Application{}, err
	}
	if a.Status != "active" {
		return store.Application{}, kit.Forbidden("application_disabled", "Application is currently disabled")
	}
	if !kit.IPAllowed(clientIP, a.IpAllowlistJson) {
		return store.Application{}, kit.Forbidden("ip_not_allowed", "Client IP is not permitted by application allowlist")
	}
	return a, nil
}

func ParseIPAllowlist(raw string) []string {
	var out []string
	if err := json.Unmarshal([]byte(strings.TrimSpace(raw)), &out); err != nil || out == nil {
		return []string{}
	}
	return out
}
