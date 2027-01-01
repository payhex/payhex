package gateway

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"strconv"
	"strings"
	"time"

	"github.com/alexedwards/argon2id"
	"github.com/payhex/payhex/backend/internal/kit"
	"github.com/payhex/payhex/backend/internal/store"
	"github.com/pquerna/otp"
	"github.com/pquerna/otp/totp"
)

const walAlertThresholdBytes int64 = 64 << 20 // 64 MiB

func (s *Service) Overview(ctx context.Context, appID string) (OverviewView, error) {
	appID = strings.TrimSpace(appID)
	settings, err := s.GetSettings(ctx)
	if err != nil {
		return OverviewView{}, err
	}
	now := time.Now().UTC()
	todayUTC := now.Truncate(24 * time.Hour).Format(time.RFC3339)
	staleSweepBefore := now.Add(-pendingStaleWindow).Format(time.RFC3339)
	m, err := s.store.Read(ctx).GetOverviewMetrics(ctx, store.GetOverviewMetricsParams{
		AppID:            appID,
		TodayUtc:         todayUTC,
		StaleSweepBefore: staleSweepBefore,
	})
	if err != nil {
		return OverviewView{}, err
	}
	quarUnswept, err := s.store.Read(ctx).SumQuarantinedUnsweptMicroUSD(ctx, appID)
	if err != nil {
		return OverviewView{}, err
	}
	chains, err := s.chainHealth(ctx, settings.MaintenanceFreeze)
	if err != nil {
		return OverviewView{}, err
	}
	return OverviewView{
		PublicOrigin:            s.cfg.PublicOrigin,
		AutoSweepConfigured:     s.cfg.ExecutorAddress != "",
		ExecutorAddress:         s.cfg.ExecutorAddress,
		OldestReviewAt:          m.OldestReviewAt,
		PendingReviews:          m.PendingReviews,
		TodayCreditedCount:      m.TodayCreditedCount,
		TodayCreditedMicroUSD:   m.TodayCreditedMicroUsd,
		TodayCreditedUSD:        kit.FormatMicroUSD(m.TodayCreditedMicroUsd),
		UnsweptCleanMicroUSD:    m.UnsweptCleanMicroUsd,
		UnsweptCleanUSD:         kit.FormatMicroUSD(m.UnsweptCleanMicroUsd),
		QuarantinedUnsweptMicro: quarUnswept,
		QuarantinedUnsweptUSD:   kit.FormatMicroUSD(quarUnswept),
		QuarantinedAddresses:    m.QuarantinedAddressCount,
		ExhaustedWebhooks:       m.ExhaustedWebhooksCount,
		AttentionSweeps:         m.AttentionSweepsCount,
		ActiveApps:              m.ActiveAppsCount,
		MaintenanceFreeze:       settings.MaintenanceFreeze,
		AutoSweepEnabled:        settings.AutoSweepEnabled,
		WALSizeBytes:            s.store.WALSizeBytes(),
		Chains:                  chains,
	}, nil
}

func (s *Service) ChainHealth(ctx context.Context) ([]ChainHealthRow, error) {
	settings, err := s.GetSettings(ctx)
	if err != nil {
		return nil, err
	}
	return s.chainHealth(ctx, settings.MaintenanceFreeze)
}

func (s *Service) chainHealth(ctx context.Context, frozen bool) ([]ChainHealthRow, error) {
	rows, err := s.store.Read(ctx).ListEVMChains(ctx)
	if err != nil {
		return nil, err
	}
	execAddr := s.cfg.ExecutorAddress
	out := make([]ChainHealthRow, 0, len(rows))
	for _, r := range rows {
		rpcs := s.cfg.RPCURLsForChain(r.Code)
		hr := ChainHealthRow{
			Code:             r.Code,
			Enabled:          r.Enabled == 1,
			Payable:          !frozen && s.payable(r),
			RPCConfigured:    len(rpcs),
			QuorumActive:     len(rpcs) >= 2,
			LastScannedBlock: r.LastScannedBlock,
			LastScanOkAt:     r.LastScanOkAt,
			LastScanError:    r.LastScanError,
		}
		if s.evm != nil {
			if spec, ok := s.evm.ChainSpec(r.Code); ok {
				hr.DisplayName = spec.DisplayName
				hr.NetworkStandard = spec.NetworkStandard
				hr.NativeSymbol = spec.NativeSymbol
				hr.ExplorerBaseURL = spec.ExplorerBaseURL
				hr.MinConfirmations = spec.MinConfirmations
				if execAddr != "" && r.GasBalanceWei != "" {
					hr.GasCheckedAt = r.GasCheckedAt
					hr.ExecutorBalanceNative, _, hr.ExecutorGasLow = s.evm.GasStatus(r.Code, r.GasBalanceWei)
				}
			}
		}
		if dep, ok := s.cfg.DeploymentForChain(r.Code); ok {
			hr.DeployerAddress = kit.EIP55Checksum(dep.ReceiverDeployer)
			hr.RegistryAddress = kit.EIP55Checksum(dep.VaultRegistry)
		}
		out = append(out, hr)
	}
	return out, nil
}

// InspectSystemContracts performs read-only on-chain health & Safe governance verification across all 4 chains.
func (s *Service) InspectSystemContracts(ctx context.Context) (SystemContractsView, error) {
	if s.evm == nil {
		return SystemContractsView{}, kit.ServiceUnavailable("evm_unconfigured", "EVM provider unavailable", 30)
	}
	specs := s.evm.SupportedChains()
	chains := make([]ChainContractStatus, 0, len(specs))
	safeOwner := ""
	if norm, ok := kit.NormalizeAddress(s.cfg.SafeOwner); ok {
		safeOwner = kit.EIP55Checksum(norm)
	}
	for _, spec := range specs {
		_, hasDep := s.cfg.DeploymentForChain(spec.Code)
		if !hasDep {
			chains = append(chains, ChainContractStatus{
				ChainCode:       spec.Code,
				ChainID:         spec.ChainID,
				DisplayName:     spec.DisplayName,
				ExplorerBaseURL: spec.ExplorerBaseURL,
				Tokens:          []TokenWhitelistStatus{},
				Error:           "Not present in deployments.json",
			})
			continue
		}
		st := s.evm.Inspect(ctx, spec, safeOwner, s.cfg.ExecutorAddress)
		chains = append(chains, st)
	}
	return SystemContractsView{
		SafeOwner:       safeOwner,
		ExecutorAddress: s.cfg.ExecutorAddress,
		Chains:          chains,
	}, nil
}

func (s *Service) CheckExecutorGas(ctx context.Context) error {
	execAddr := s.cfg.ExecutorAddress
	if execAddr == "" || s.evm == nil {
		return nil
	}
	rows, err := s.store.Read(ctx).ListEVMChains(ctx)
	if err != nil {
		return err
	}
	var failures []error
	for _, r := range rows {
		if r.Enabled == 0 {
			continue
		}
		spec, ok := s.evm.ChainSpec(r.Code)
		if !ok || len(s.cfg.RPCURLsForChain(r.Code)) == 0 {
			continue
		}
		balWei, err := s.evm.GasBalance(ctx, r.Code, execAddr)
		if err != nil {
			failures = append(failures, fmt.Errorf("%s: %w", r.Code, err))
			continue
		}
		now := kit.NowUTC()
		if err := s.store.Write(ctx).UpdateGasBalance(ctx, store.UpdateGasBalanceParams{Code: r.Code, GasBalanceWei: balWei, GasCheckedAt: &now}); err != nil {
			return err
		}
		if balance, threshold, low := s.evm.GasStatus(r.Code, balWei); low && s.alerter != nil {
			s.alerter.Notify(ctx, "p1", "Executor gas balance low ("+r.Code+")",
				fmt.Sprintf("executor=%s balance=%s %s (warning threshold=%s %s)",
					execAddr, balance, spec.NativeSymbol, threshold, spec.NativeSymbol))
		}
	}
	return errors.Join(failures...)
}

func (s *Service) SetChainEnabled(ctx context.Context, actor, clientIP, code string, enabled bool) error {
	c := strings.ToLower(strings.TrimSpace(code))
	if _, err := s.store.Read(ctx).GetEVMChain(ctx, c); err != nil {
		return kit.NotFound("Chain not found")
	}
	err := s.store.WithinTx(ctx, func(txCtx context.Context) error {
		if err := s.store.Write(txCtx).UpdateEVMChainEnabled(txCtx, store.UpdateEVMChainEnabledParams{
			Enabled:   b2i(enabled),
			UpdatedAt: kit.NowUTC(),
			Code:      c,
		}); err != nil {
			return err
		}
		return s.store.AppendAudit(txCtx, actor, "chains.set_enabled", "evm_chain", c, map[string]any{"enabled": enabled}, clientIP)
	})
	if err == nil && s.alerter != nil {
		s.alerter.Notify(ctx, "p1", "Chain switch updated", fmt.Sprintf("actor=%s chain=%s enabled=%v", actor, c, enabled))
	}
	return err
}

func (s *Service) ResetChainCursor(ctx context.Context, actor, clientIP, code string, blockNum int64, note string) error {
	c := strings.ToLower(strings.TrimSpace(code))
	note = strings.TrimSpace(note)
	if note == "" {
		return kit.BadRequest("missing_note", "Audit note is required to reset chain scan cursor", "note")
	}
	if blockNum < 0 {
		return kit.BadRequest("invalid_block", "block_number must be >= 0", "block_number")
	}
	prev, err := s.store.Read(ctx).GetEVMChain(ctx, c)
	if err != nil {
		return kit.NotFound("Chain not found")
	}
	err = s.store.WithinTx(ctx, func(txCtx context.Context) error {
		if err := s.store.Write(txCtx).ResetEVMChainCursor(txCtx, store.ResetEVMChainCursorParams{
			ScanStartBlock: blockNum,
			UpdatedAt:      kit.NowUTC(),
			Code:           c,
		}); err != nil {
			return err
		}
		return s.store.AppendAudit(txCtx, actor, "chains.reset_cursor", "evm_chain", c, map[string]any{
			"previous_block": prev.LastScannedBlock,
			"previous_hash":  prev.LastScannedHash,
			"new_block":      blockNum,
			"note":           note,
		}, clientIP)
	})
	if err == nil && s.alerter != nil {
		s.alerter.Notify(ctx, "p1", "Chain scan cursor reset ("+c+")",
			fmt.Sprintf("actor=%s prev_block=%d new_block=%d note=%s", actor, prev.LastScannedBlock, blockNum, note))
	}
	return err
}

// ExportTransfersCSV streams a UTF-8 BOM, CWE-1236 formula-safe CSV inside an MVCC read snapshot,
// strictly honoring all filter parameters (from, to, app_id, chain, status).
func (s *Service) ExportTransfersCSV(ctx context.Context, fromAt, toAt, appID, chainCode, status string, w io.Writer) (truncated bool, err error) {
	const maxRows = 10_000
	var rows []store.Transfer
	err = s.store.WithinReadTx(ctx, func(txCtx context.Context) error {
		var qErr error
		rows, qErr = s.store.Read(txCtx).ListTransfersForCSV(txCtx, store.ListTransfersForCSVParams{
			FromAt:    strings.TrimSpace(fromAt),
			ToAt:      strings.TrimSpace(toAt),
			AppID:     strings.TrimSpace(appID),
			ChainCode: strings.ToLower(strings.TrimSpace(chainCode)),
			Status:    strings.ToLower(strings.TrimSpace(status)),
			LimitN:    maxRows + 1,
		})
		return qErr
	})
	if err != nil {
		return false, err
	}
	if len(rows) > maxRows {
		truncated = true
		rows = rows[:maxRows]
	}
	_, _ = w.Write([]byte{0xEF, 0xBB, 0xBF})
	cw := csv.NewWriter(w)
	_ = cw.Write([]string{
		"transfer_id", "created_at", "app_id", "owner_kind", "owner_id",
		"chain", "token", "amount_usd", "raw_amount", "status", "kyt_status",
		"from_address", "to_address", "tx_hash", "log_index", "swept_at", "swept_tx_hash",
	})
	for _, r := range rows {
		sweptAt := ""
		if r.SweptAt != nil {
			sweptAt = *r.SweptAt
		}
		_ = cw.Write([]string{
			kit.SanitizeCSVCell(r.ID),
			kit.SanitizeCSVCell(r.CreatedAt),
			kit.SanitizeCSVCell(r.AppID),
			kit.SanitizeCSVCell(r.OwnerKind),
			kit.SanitizeCSVCell(r.OwnerID),
			kit.SanitizeCSVCell(r.ChainCode),
			kit.SanitizeCSVCell(r.TokenSymbol),
			kit.FormatMicroUSD(r.AmountMicroUsd),
			kit.SanitizeCSVCell(r.RawAmount),
			kit.SanitizeCSVCell(r.Status),
			kit.SanitizeCSVCell(r.KytStatus),
			kit.SanitizeCSVCell(r.FromAddress),
			kit.SanitizeCSVCell(r.ToAddress),
			kit.SanitizeCSVCell(r.TxHash),
			fmt.Sprintf("%d", r.LogIndex),
			kit.SanitizeCSVCell(sweptAt),
			kit.SanitizeCSVCell(r.SweptTxHash),
		})
	}
	cw.Flush()
	return truncated, cw.Error()
}

func (s *Service) GetSettings(ctx context.Context) (SettingsView, error) {
	var v SettingsView
	q := s.store.Read(ctx)
	for key, target := range map[string]*bool{SettingMaintenanceFreeze: &v.MaintenanceFreeze, SettingAutoSweepEnabled: &v.AutoSweepEnabled} {
		value, err := q.GetSystemSetting(ctx, key)
		if err != nil {
			return v, err
		}
		if value != "true" && value != "false" {
			return v, fmt.Errorf("invalid setting %s", key)
		}
		*target = value == "true"
	}
	raw, err := q.GetSystemSetting(ctx, SettingSweepThresholdMicro)
	if err != nil {
		return v, err
	}
	v.SweepThresholdMicroUSD, err = strconv.ParseInt(raw, 10, 64)
	if err != nil || v.SweepThresholdMicroUSD < 1_000_000 {
		return v, fmt.Errorf("invalid sweep threshold")
	}
	v.SweepThresholdUSD = kit.FormatMicroUSD(v.SweepThresholdMicroUSD)
	return v, nil
}

type UpdateSettingsInput struct {
	MaintenanceFreeze      *bool
	AutoSweepEnabled       *bool
	SweepThresholdMicroUSD *int64
}

func (s *Service) UpdateSettings(ctx context.Context, actor, clientIP string, in UpdateSettingsInput) (SettingsView, error) {
	changes := map[string]any{}
	err := s.store.WithinTx(ctx, func(txCtx context.Context) error {
		if in.MaintenanceFreeze != nil {
			val := "false"
			if *in.MaintenanceFreeze {
				val = "true"
			}
			if err := s.store.SetSetting(txCtx, SettingMaintenanceFreeze, val); err != nil {
				return err
			}
			changes["maintenance_freeze"] = *in.MaintenanceFreeze
		}
		if in.AutoSweepEnabled != nil {
			val := "false"
			if *in.AutoSweepEnabled {
				val = "true"
			}
			if err := s.store.SetSetting(txCtx, SettingAutoSweepEnabled, val); err != nil {
				return err
			}
			changes["auto_sweep_enabled"] = *in.AutoSweepEnabled
		}
		if in.SweepThresholdMicroUSD != nil {
			if *in.SweepThresholdMicroUSD < 1_000_000 {
				return kit.BadRequest("invalid_threshold", "sweep_threshold_micro_usd must be >= 1000000 ($1)")
			}
			if err := s.store.SetSetting(txCtx, SettingSweepThresholdMicro, fmt.Sprintf("%d", *in.SweepThresholdMicroUSD)); err != nil {
				return err
			}
			changes["sweep_threshold_micro_usd"] = *in.SweepThresholdMicroUSD
		}
		return s.store.AppendAudit(txCtx, actor, "settings.update", "system_settings", "global", changes, clientIP)
	})
	if err != nil {
		return SettingsView{}, err
	}
	if s.alerter != nil && (in.MaintenanceFreeze != nil || in.AutoSweepEnabled != nil) {
		b, _ := json.Marshal(changes)
		s.alerter.Notify(ctx, "p1", "Critical system setting changed", fmt.Sprintf("actor=%s changes=%s", actor, string(b)))
	}
	return s.GetSettings(ctx)
}

func (s *Service) ListAuditLogs(ctx context.Context, actionPrefix, auditID, cursor string, limit int) (AuditLogPageView, error) {
	if limit <= 0 || limit > 100 {
		limit = 30
	}
	var curAt, curID string
	if cursor != "" {
		if a, id, ok := store.DecodeCursor(cursor); ok {
			curAt, curID = a, id
		}
	}
	rows, err := s.store.Read(ctx).ListAuditLogsCursor(ctx, store.ListAuditLogsCursorParams{
		AuditID:      strings.TrimSpace(auditID),
		ActionPrefix: strings.TrimSpace(actionPrefix),
		CursorAt:     curAt,
		CursorID:     curID,
		LimitN:       int64(limit + 1),
	})
	if err != nil {
		return AuditLogPageView{}, err
	}
	hasMore := len(rows) > limit
	if hasMore {
		rows = rows[:limit]
	}
	var next string
	if hasMore && len(rows) > 0 {
		last := rows[len(rows)-1]
		next = store.EncodeCursor(last.CreatedAt, last.ID)
	}
	out := make([]AuditLogView, 0, len(rows))
	for _, r := range rows {
		out = append(out, AuditLogView{
			ID:         r.ID,
			Actor:      r.Actor,
			Action:     r.Action,
			EntityType: r.EntityType,
			EntityID:   r.EntityID,
			DetailJSON: r.DetailJson,
			ClientIP:   r.ClientIp,
			CreatedAt:  r.CreatedAt,
		})
	}
	return AuditLogPageView{Data: out, NextCursor: next, HasMore: hasMore}, nil
}

func (s *Service) RunDailyWatchdog(ctx context.Context) error {
	rep, err := s.store.VerifyInvariants(ctx)
	if err != nil {
		if s.alerter != nil {
			s.alerter.Notify(ctx, "p0", "Daily invariant watchdog failed", err.Error())
		}
		return err
	}
	if !rep.Healthy() && s.alerter != nil {
		b, _ := json.Marshal(rep)
		s.alerter.Notify(ctx, "p0", "FINANCIAL INVARIANT VIOLATION DETECTED", string(b))
	}
	return s.store.OptimizeAndGC(ctx, kit.NowUTC())
}

func (s *Service) CheckWALHealth(ctx context.Context) error {
	sz := s.store.WALSizeBytes()
	if sz >= walAlertThresholdBytes && s.alerter != nil {
		s.alerter.Notify(ctx, "p0", "SQLite WAL bloat detected",
			fmt.Sprintf("WAL size %d bytes exceeds 64 MiB threshold; verify Litestream sidecar health", sz))
	}
	return nil
}

func (s *Service) VerifyLocalAdminLogin(ctx context.Context, email, password, totpCode, clientIP string) (string, error) {
	if strings.ToLower(strings.TrimSpace(s.cfg.AdminAuthMode)) != "local_totp" {
		return "", kit.Forbidden("local_login_disabled", "Local admin login is disabled when Cloudflare Access mode is active")
	}
	if !strings.EqualFold(strings.TrimSpace(email), strings.TrimSpace(s.cfg.AdminEmail)) {
		return "", kit.Unauthorized("invalid_credentials", "Invalid credentials")
	}
	if strings.TrimSpace(s.cfg.AdminPasswordHash) == "" {
		if !s.cfg.DevMode || password != "payhex-dev" {
			return "", kit.Unauthorized("admin_password_unconfigured", "PAYHEX_ADMIN_PASSWORD_HASH is not configured")
		}
	} else {
		ok, err := argon2id.ComparePasswordAndHash(password, s.cfg.AdminPasswordHash)
		if err != nil || !ok {
			return "", kit.Unauthorized("invalid_credentials", "Invalid credentials")
		}
	}
	now := time.Now().UTC()
	var step int64
	if s.cfg.TOTPRequired() {
		secret := strings.TrimSpace(s.cfg.AdminTOTPSecret)
		code := strings.TrimSpace(totpCode)
		if secret == "" {
			return "", kit.Unauthorized("totp_unconfigured", "2FA TOTP is mandatory in production; configure PAYHEX_ADMIN_TOTP_SECRET")
		}
		// Match the library's one-step tolerance while retaining the exact counter consumed.
		for _, offset := range []int64{0, -1, 1} {
			candidate := now.Unix()/30 + offset
			if valid, _ := totp.ValidateCustom(code, secret, time.Unix(candidate*30, 0), totp.ValidateOpts{Period: 30, Digits: otp.DigitsSix, Algorithm: otp.AlgorithmSHA1}); valid {
				step = candidate
				break
			}
		}
		if step == 0 {
			return "", kit.Unauthorized("invalid_totp", "Valid 6-digit 2FA verification code is required")
		}
	}
	sid := kit.NewID("ases")
	err := s.store.WithinTx(ctx, func(ctx context.Context) error {
		q := s.store.Write(ctx)
		if step != 0 {
			n, err := q.ConsumeTOTP(ctx, store.ConsumeTOTPParams{Value: strconv.FormatInt(step, 10), UpdatedAt: now.Format(time.RFC3339)})
			if err != nil {
				return err
			}
			if n != 1 {
				return kit.Unauthorized("totp_replayed", "Code already used. Wait for the next code")
			}
		}
		if err := q.CreateAdminSession(ctx, store.CreateAdminSessionParams{
			ID:        sid,
			Email:     strings.ToLower(strings.TrimSpace(s.cfg.AdminEmail)),
			CreatedIp: clientIP,
			ExpiresAt: now.Add(12 * time.Hour).Format(time.RFC3339),
			CreatedAt: now.Format(time.RFC3339),
		}); err != nil {
			return err
		}
		return s.store.AppendAudit(ctx, s.cfg.AdminEmail, "admin.login", "admin_session", sid, nil, clientIP)
	})
	if err != nil {
		return "", err
	}
	return sid, nil
}

func (s *Service) ValidateLocalSession(ctx context.Context, sessionID string) (string, bool) {
	if strings.TrimSpace(sessionID) == "" {
		return "", false
	}
	row, err := s.store.Read(ctx).GetAdminSession(ctx, strings.TrimSpace(sessionID))
	if err != nil {
		return "", false
	}
	exp, err := time.Parse(time.RFC3339, row.ExpiresAt)
	if err != nil || time.Now().UTC().After(exp) {
		return "", false
	}
	return row.Email, true
}

func (s *Service) DeleteLocalSession(ctx context.Context, sessionID string) error {
	if strings.TrimSpace(sessionID) == "" {
		return nil
	}
	return s.store.Write(ctx).DeleteAdminSession(ctx, strings.TrimSpace(sessionID))
}
