package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humago"
	"github.com/payhex/payhex/backend/internal/gateway"
	"github.com/payhex/payhex/backend/internal/kit"
)

const adminSessionCookieName = "payhex_admin_session"

type ctxAdminEmailKey struct{}

func adminEmailFromCtx(ctx context.Context) string {
	if s, ok := ctx.Value(ctxAdminEmailKey{}).(string); ok && s != "" {
		return s
	}
	return "admin@payhex.local"
}

// NewAdminRouter builds the physically isolated admin handler (:8090 / unix socket) + embedded Admin Console SPA.
func NewAdminRouter(deps Dependencies) (http.Handler, huma.API) {
	mux := http.NewServeMux()
	cfVer := newCFAccessVerifier(deps.Cfg)

	mux.HandleFunc("GET /health/ready", func(w http.ResponseWriter, r *http.Request) {
		if deps.PingDB != nil {
			if err := deps.PingDB(r.Context()); err != nil {
				http.Error(w, "db_unhealthy", http.StatusServiceUnavailable)
				return
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"ready"}`))
	})

	trustCFAdmin := deps.Cfg.TrustCFHeaders
	loginLim := newIPRateLimiter(10, 5)
	mux.HandleFunc("POST /admin/v1/auth/login", func(w http.ResponseWriter, r *http.Request) {
		clientIP := clientIPFromRequest(r, trustCFAdmin)
		if !loginLim.allow(clientIP) {
			w.Header().Set("Retry-After", "60")
			writeJSONError(w, http.StatusTooManyRequests, "rate_limited", "Too many login attempts; please wait 60 seconds")
			return
		}
		var body struct {
			Email    string `json:"email"`
			Password string `json:"password"`
			TOTPCode string `json:"totp_code"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeJSONError(w, http.StatusBadRequest, "invalid_json", "Invalid JSON body")
			return
		}
		sid, err := deps.Gateway.VerifyLocalAdminLogin(r.Context(), body.Email, body.Password, body.TOTPCode, clientIP)
		if err != nil {
			status := http.StatusUnauthorized
			code := "auth_failed"
			msg := "Invalid credentials"
			if ae, ok := kit.AsAppError(err); ok {
				status = ae.Status
				code = ae.Code
				msg = ae.Message
			}
			writeJSONError(w, status, code, msg)
			return
		}
		http.SetCookie(w, &http.Cookie{
			Name:     adminSessionCookieName,
			Value:    sid,
			Path:     "/",
			HttpOnly: true,
			SameSite: http.SameSiteLaxMode,
			Secure:   isSecureRequest(r, trustCFAdmin),
			MaxAge:   12 * 3600,
		})
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	})

	mux.HandleFunc("POST /admin/v1/auth/logout", func(w http.ResponseWriter, r *http.Request) {
		if c, err := r.Cookie(adminSessionCookieName); err == nil {
			_ = deps.Gateway.DeleteLocalSession(r.Context(), c.Value)
		}
		http.SetCookie(w, &http.Cookie{
			Name:     adminSessionCookieName,
			Value:    "",
			Path:     "/",
			HttpOnly: true,
			SameSite: http.SameSiteLaxMode,
			Secure:   isSecureRequest(r, trustCFAdmin),
			MaxAge:   -1,
		})
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	})

	mux.HandleFunc("GET /admin/v1/auth/me", func(w http.ResponseWriter, r *http.Request) {
		email, ok := authenticateAdminRequest(r, deps, cfVer)
		w.Header().Set("Content-Type", "application/json")
		if !ok {
			w.WriteHeader(http.StatusUnauthorized)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"authenticated": false,
				"mode":          deps.Cfg.AdminAuthMode,
				"totp_required": deps.Cfg.TOTPRequired(),
				"dev_mode":      deps.Cfg.DevMode,
			})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"authenticated": true,
			"email":         email,
			"mode":          deps.Cfg.AdminAuthMode,
			"totp_required": deps.Cfg.TOTPRequired(),
			"dev_mode":      deps.Cfg.DevMode,
			"public_origin": deps.Cfg.PublicOrigin,
		})
	})

	// MVCC CSV export endpoint (UTF-8 BOM + CWE-1236 formula defense + ALL 5 query filters honored!)
	// Authentication is enforced by the outer `protected` middleware for all /admin/v1/* routes.
	mux.HandleFunc("GET /admin/v1/transfers/export.csv", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		var buf bytes.Buffer
		truncated, err := deps.Gateway.ExportTransfersCSV(
			r.Context(),
			q.Get("from"),
			q.Get("to"),
			q.Get("app_id"),
			q.Get("chain"),
			q.Get("status"),
			&buf,
		)
		if err != nil {
			http.Error(w, `{"code":"export_failed","message":"CSV export failed"}`, http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="payhex-transfers.csv"`)
		if truncated {
			w.Header().Set("X-Export-Truncated", "true")
		}
		_, _ = w.Write(buf.Bytes())
	})

	humaCfg := huma.DefaultConfig("PayHex Admin API", "1.1.1")
	humaCfg.OpenAPIPath = "/admin/v1/openapi"
	humaCfg.DocsPath = "/admin/v1/docs"
	humaCfg.SchemasPath = "/admin/v1/schemas"

	adminAPI := humago.New(mux, humaCfg)
	registerAdminV1(adminAPI, deps)

	mux.Handle("/", serveSPA(deps.AdminFS))

	protected := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		if strings.HasPrefix(p, "/admin/v1/") {
			if !verifySameOriginCSRF(r) {
				writeJSONError(w, http.StatusForbidden, "csrf_origin_mismatch", "Cross-origin state-changing request rejected")
				return
			}
			if !strings.HasPrefix(p, "/admin/v1/auth/") {
				email, ok := authenticateAdminRequest(r, deps, cfVer)
				if !ok {
					writeJSONError(w, http.StatusUnauthorized, "unauthorized", "Admin authentication required")
					return
				}
				r = r.WithContext(context.WithValue(r.Context(), ctxAdminEmailKey{}, email))
			}
		}
		mux.ServeHTTP(w, r)
	})

	return securityHeaders(false, withClientIP(trustCFAdmin, protected)), adminAPI
}

func authenticateAdminRequest(r *http.Request, deps Dependencies, cfVer *cfAccessVerifier) (string, bool) {
	mode := strings.ToLower(strings.TrimSpace(deps.Cfg.AdminAuthMode))
	if mode == "cf_access" {
		jwtTok := strings.TrimSpace(r.Header.Get("Cf-Access-Jwt-Assertion"))
		if jwtTok == "" {
			if c, err := r.Cookie("CF_Authorization"); err == nil {
				jwtTok = c.Value
			}
		}
		return cfVer.verify(r.Context(), jwtTok)
	}
	if c, err := r.Cookie(adminSessionCookieName); err == nil {
		if email, ok := deps.Gateway.ValidateLocalSession(r.Context(), c.Value); ok {
			return email, true
		}
	}
	return "", false
}

type okOut struct {
	Body struct {
		OK bool `json:"ok"`
	}
}

func okResponse() *okOut {
	o := &okOut{}
	o.Body.OK = true
	return o
}

func registerAdminV1(hapi huma.API, deps Dependencies) {
	// 1. Overview & Global Command Search (⌘K)
	type appScopeIn struct {
		AppID string `query:"app_id"`
	}
	type overviewOut struct {
		Body gateway.OverviewView
	}
	huma.Register(hapi, huma.Operation{
		OperationID: "admin-overview",
		Method:      http.MethodGet,
		Path:        "/admin/v1/overview",
		Summary:     "Operator overview KPIs, pending reviews, clean sweepable totals, and chain health",
		Tags:        []string{"Overview"},
	}, func(ctx context.Context, in *appScopeIn) (*overviewOut, error) {
		v, err := deps.Gateway.Overview(ctx, in.AppID)
		if err != nil {
			return nil, mapErr(err)
		}
		return &overviewOut{Body: v}, nil
	})

	type searchIn struct {
		AppID string `query:"app_id"`
		Query string `query:"q" required:"true"`
	}
	type searchOut struct {
		Body gateway.SearchResultView
	}
	huma.Register(hapi, huma.Operation{
		OperationID: "admin-search",
		Method:      http.MethodGet,
		Path:        "/admin/v1/search",
		Summary:     "Global quick search across transfers, orders, and deposit accounts",
		Tags:        []string{"Overview"},
	}, func(ctx context.Context, in *searchIn) (*searchOut, error) {
		q := strings.TrimSpace(in.Query)
		if len(q) < 2 {
			return &searchOut{Body: gateway.SearchResultView{
				Transfers:       []gateway.TransferView{},
				Orders:          []gateway.AdminOrderView{},
				DepositAccounts: []gateway.AdminDepositAccountView{},
			}}, nil
		}
		txPage, err := deps.Gateway.ListTransfers(ctx, "", "", in.AppID, q, "", 6)
		if err != nil {
			return nil, mapErr(err)
		}
		ordPage, err := deps.Gateway.ListAdminOrders(ctx, in.AppID, "", q, "", 6)
		if err != nil {
			return nil, mapErr(err)
		}
		depPage, err := deps.Gateway.ListAdminDepositAccounts(ctx, in.AppID, q, "", 6)
		if err != nil {
			return nil, mapErr(err)
		}
		return &searchOut{Body: gateway.SearchResultView{
			Transfers:       txPage.Data,
			Orders:          ordPage.Data,
			DepositAccounts: depPage.Data,
		}}, nil
	})

	// 2. Applications
	type appsListOut struct {
		Body struct {
			Data []gateway.ApplicationView `json:"data"`
		}
	}
	huma.Register(hapi, huma.Operation{
		OperationID: "admin-list-apps",
		Method:      http.MethodGet,
		Path:        "/admin/v1/apps",
		Summary:     "List all merchant applications",
		Tags:        []string{"Applications"},
	}, func(ctx context.Context, _ *struct{}) (*appsListOut, error) {
		rows, err := deps.Gateway.ListApps(ctx)
		if err != nil {
			return nil, mapErr(err)
		}
		out := &appsListOut{}
		out.Body.Data = rows
		return out, nil
	})

	type createAppIn struct {
		Body struct {
			Name                   string   `json:"name" required:"true"`
			BrandName              string   `json:"brand_name,omitempty"`
			BrandAccent            string   `json:"brand_accent,omitempty"`
			BrandLogoURL           string   `json:"brand_logo_url,omitempty"`
			HostedCheckoutEnabled  bool     `json:"hosted_checkout_enabled"`
			WebhookURL             string   `json:"webhook_url,omitempty"`
			IPAllowlist            []string `json:"ip_allowlist,omitempty"`
			MinDepositMicroUSD     int64    `json:"min_deposit_micro_usd"`
			OrderToleranceMicroUSD int64    `json:"order_tolerance_micro_usd"`
			AutoRotateOnQuarantine bool     `json:"auto_rotate_on_quarantine"`
		}
	}
	type createAppOut struct {
		Body gateway.CreatedApp
	}
	huma.Register(hapi, huma.Operation{
		OperationID: "admin-create-app",
		Method:      http.MethodPost,
		Path:        "/admin/v1/apps",
		Summary:     "Create an isolated application and return one-time API key & webhook secret",
		Tags:        []string{"Applications"},
	}, func(ctx context.Context, in *createAppIn) (*createAppOut, error) {
		created, err := deps.Gateway.CreateApp(ctx, adminEmailFromCtx(ctx), clientIPFromCtx(ctx), gateway.CreateAppInput{
			Name:                   in.Body.Name,
			BrandName:              in.Body.BrandName,
			BrandAccent:            in.Body.BrandAccent,
			BrandLogoURL:           in.Body.BrandLogoURL,
			HostedCheckoutEnabled:  in.Body.HostedCheckoutEnabled,
			WebhookURL:             in.Body.WebhookURL,
			IPAllowlist:            in.Body.IPAllowlist,
			MinDepositMicroUSD:     in.Body.MinDepositMicroUSD,
			OrderToleranceMicroUSD: in.Body.OrderToleranceMicroUSD,
			AutoRotateOnQuarantine: in.Body.AutoRotateOnQuarantine,
		})
		if err != nil {
			return nil, mapErr(err)
		}
		return &createAppOut{Body: created}, nil
	})

	type patchAppIn struct {
		ID   string `path:"id"`
		Body struct {
			Name                   *string   `json:"name,omitempty"`
			BrandName              *string   `json:"brand_name,omitempty"`
			BrandAccent            *string   `json:"brand_accent,omitempty"`
			BrandLogoURL           *string   `json:"brand_logo_url,omitempty"`
			HostedCheckoutEnabled  *bool     `json:"hosted_checkout_enabled,omitempty"`
			WebhookURL             *string   `json:"webhook_url,omitempty"`
			IPAllowlist            *[]string `json:"ip_allowlist,omitempty"`
			MinDepositMicroUSD     *int64    `json:"min_deposit_micro_usd,omitempty"`
			OrderToleranceMicroUSD *int64    `json:"order_tolerance_micro_usd,omitempty"`
			AutoRotateOnQuarantine *bool     `json:"auto_rotate_on_quarantine,omitempty"`
			Status                 *string   `json:"status,omitempty"`
		}
	}
	type appOut struct {
		Body gateway.ApplicationView
	}
	huma.Register(hapi, huma.Operation{
		OperationID: "admin-patch-app",
		Method:      http.MethodPatch,
		Path:        "/admin/v1/apps/{id}",
		Summary:     "Partially update application settings",
		Tags:        []string{"Applications"},
	}, func(ctx context.Context, in *patchAppIn) (*appOut, error) {
		updated, err := deps.Gateway.UpdateApp(ctx, adminEmailFromCtx(ctx), clientIPFromCtx(ctx), in.ID, gateway.UpdateAppInput{
			Name:                   in.Body.Name,
			BrandName:              in.Body.BrandName,
			BrandAccent:            in.Body.BrandAccent,
			BrandLogoURL:           in.Body.BrandLogoURL,
			HostedCheckoutEnabled:  in.Body.HostedCheckoutEnabled,
			WebhookURL:             in.Body.WebhookURL,
			IPAllowlist:            in.Body.IPAllowlist,
			MinDepositMicroUSD:     in.Body.MinDepositMicroUSD,
			OrderToleranceMicroUSD: in.Body.OrderToleranceMicroUSD,
			AutoRotateOnQuarantine: in.Body.AutoRotateOnQuarantine,
			Status:                 in.Body.Status,
		})
		if err != nil {
			return nil, mapErr(err)
		}
		return &appOut{Body: updated}, nil
	})

	type pathIDIn struct {
		ID string `path:"id"`
	}
	type secretOut struct {
		Body struct {
			Secret string `json:"secret"`
		}
	}
	huma.Register(hapi, huma.Operation{
		OperationID: "admin-rotate-api-key",
		Method:      http.MethodPost,
		Path:        "/admin/v1/apps/{id}/rotate-api-key",
		Summary:     "Rotate application Bearer API key",
		Tags:        []string{"Applications"},
	}, func(ctx context.Context, in *pathIDIn) (*secretOut, error) {
		raw, err := deps.Gateway.RotateAppAPIKey(ctx, adminEmailFromCtx(ctx), clientIPFromCtx(ctx), in.ID)
		if err != nil {
			return nil, mapErr(err)
		}
		out := &secretOut{}
		out.Body.Secret = raw
		return out, nil
	})

	huma.Register(hapi, huma.Operation{
		OperationID: "admin-rotate-webhook-secret",
		Method:      http.MethodPost,
		Path:        "/admin/v1/apps/{id}/rotate-webhook-secret",
		Summary:     "Rotate application Standard Webhooks signing secret (24h dual-signature grace period)",
		Tags:        []string{"Applications"},
	}, func(ctx context.Context, in *pathIDIn) (*secretOut, error) {
		raw, err := deps.Gateway.RotateAppWebhookSecret(ctx, adminEmailFromCtx(ctx), clientIPFromCtx(ctx), in.ID)
		if err != nil {
			return nil, mapErr(err)
		}
		out := &secretOut{}
		out.Body.Secret = raw
		return out, nil
	})

	type appVaultsOut struct {
		Body struct {
			Data []gateway.AppChainVaultView `json:"data"`
		}
	}
	huma.Register(hapi, huma.Operation{
		OperationID: "admin-app-vaults",
		Method:      http.MethodGet,
		Path:        "/admin/v1/apps/{id}/vaults",
		Summary:     "Read-only on-chain resolution of each chain's VaultRegistry destination for an application",
		Tags:        []string{"Applications"},
	}, func(ctx context.Context, in *pathIDIn) (*appVaultsOut, error) {
		rows, err := deps.Gateway.ResolveAppVaults(ctx, in.ID)
		if err != nil {
			return nil, mapErr(err)
		}
		out := &appVaultsOut{}
		out.Body.Data = rows
		return out, nil
	})

	type testWebhookOut struct {
		Body gateway.TestWebhookResult
	}
	huma.Register(hapi, huma.Operation{
		OperationID: "admin-test-app-webhook",
		Method:      http.MethodPost,
		Path:        "/admin/v1/apps/{id}/test-webhook",
		Summary:     "Send a signed Standard Webhooks webhook.test event synchronously",
		Tags:        []string{"Applications"},
	}, func(ctx context.Context, in *pathIDIn) (*testWebhookOut, error) {
		res, err := deps.Gateway.SendTestWebhook(ctx, adminEmailFromCtx(ctx), clientIPFromCtx(ctx), in.ID)
		if err != nil {
			return nil, mapErr(err)
		}
		return &testWebhookOut{Body: res}, nil
	})

	// 3. Payments: Transfers, Pending Transfers, Orders, Deposit Accounts, Payment Links
	type adminListTransfersIn struct {
		Status string `query:"status"`
		Chain  string `query:"chain"`
		AppID  string `query:"app_id"`
		Query  string `query:"q"`
		Cursor string `query:"cursor"`
		Limit  int    `query:"limit"`
	}
	type transferPageOut struct {
		Body gateway.TransferPageView
	}
	huma.Register(hapi, huma.Operation{
		OperationID: "admin-list-transfers",
		Method:      http.MethodGet,
		Path:        "/admin/v1/transfers",
		Summary:     "Cursor-paginated search and filter across confirmed on-chain transfers",
		Tags:        []string{"Transfers"},
	}, func(ctx context.Context, in *adminListTransfersIn) (*transferPageOut, error) {
		page, err := deps.Gateway.ListTransfers(ctx, in.Status, in.Chain, in.AppID, in.Query, in.Cursor, in.Limit)
		if err != nil {
			return nil, mapErr(err)
		}
		return &transferPageOut{Body: page}, nil
	})

	type reviewQueueIn struct {
		AppID  string `query:"app_id"`
		Reason string `query:"reason"`
		Min    int64  `query:"min_micro_usd" minimum:"0"`
		Max    int64  `query:"max_micro_usd" minimum:"0"`
		Cursor string `query:"cursor"`
		Limit  int    `query:"limit"`
	}
	huma.Register(hapi, huma.Operation{
		OperationID: "admin-review-queue", Method: http.MethodGet, Path: "/admin/v1/transfers/reviews",
		Summary: "Oldest outstanding reviews first, filtered before pagination", Tags: []string{"Transfers"},
	}, func(ctx context.Context, in *reviewQueueIn) (*transferPageOut, error) {
		page, err := deps.Gateway.ReviewQueue(ctx, in.AppID, in.Reason, in.Min, in.Max, in.Cursor, in.Limit)
		if err != nil {
			return nil, mapErr(err)
		}
		return &transferPageOut{Body: page}, nil
	})
	type activityIn struct {
		ID    string `path:"id"`
		AppID string `query:"app_id"`
	}
	type activityOut struct{ Body gateway.TransferActivityView }
	huma.Register(hapi, huma.Operation{
		OperationID: "admin-transfer-activity", Method: http.MethodGet, Path: "/admin/v1/transfers/{id}/activity",
		Summary: "Inspect a transfer, its reviews and associated merchant notifications", Tags: []string{"Transfers"},
	}, func(ctx context.Context, in *activityIn) (*activityOut, error) {
		v, err := deps.Gateway.TransferActivity(ctx, in.AppID, in.ID)
		if err != nil {
			return nil, mapErr(err)
		}
		return &activityOut{Body: v}, nil
	})

	type pendingTransfersOut struct {
		Body struct {
			Data []gateway.PendingTransferView `json:"data"`
		}
	}
	huma.Register(hapi, huma.Operation{
		OperationID: "admin-list-pending-transfers",
		Method:      http.MethodGet,
		Path:        "/admin/v1/transfers/pending",
		Summary:     "List live confirming on-chain transfers awaiting min_confirmations",
		Tags:        []string{"Transfers"},
	}, func(ctx context.Context, in *appScopeIn) (*pendingTransfersOut, error) {
		rows, err := deps.Gateway.ListPendingTransfers(ctx, in.AppID, 50)
		if err != nil {
			return nil, mapErr(err)
		}
		out := &pendingTransfersOut{}
		out.Body.Data = rows
		return out, nil
	})

	type adminListOrdersIn struct {
		AppID  string `query:"app_id"`
		Status string `query:"status"`
		Query  string `query:"q"`
		Cursor string `query:"cursor"`
		Limit  int    `query:"limit"`
	}
	type orderPageOut struct {
		Body gateway.AdminOrderPageView
	}
	huma.Register(hapi, huma.Operation{
		OperationID: "admin-list-payment-orders",
		Method:      http.MethodGet,
		Path:        "/admin/v1/payment-orders",
		Summary:     "Cursor-paginated list of payment orders across applications",
		Tags:        []string{"Payment Orders"},
	}, func(ctx context.Context, in *adminListOrdersIn) (*orderPageOut, error) {
		page, err := deps.Gateway.ListAdminOrders(ctx, in.AppID, in.Status, in.Query, in.Cursor, in.Limit)
		if err != nil {
			return nil, mapErr(err)
		}
		return &orderPageOut{Body: page}, nil
	})

	type markOrderPaidIn struct {
		ID   string `path:"id"`
		Body struct {
			Note string `json:"note" required:"true"`
		}
	}
	type adminOrderOut struct {
		Body gateway.AdminOrderView
	}
	huma.Register(hapi, huma.Operation{
		OperationID: "admin-mark-payment-order-paid",
		Method:      http.MethodPost,
		Path:        "/admin/v1/payment-orders/{id}/mark-paid",
		Summary:     "Mark a partially-paid open order as paid with audit trail",
		Tags:        []string{"Payment Orders"},
	}, func(ctx context.Context, in *markOrderPaidIn) (*adminOrderOut, error) {
		ord, err := deps.Gateway.AdminForceMarkPaid(ctx, adminEmailFromCtx(ctx), clientIPFromCtx(ctx), in.ID, in.Body.Note)
		if err != nil {
			return nil, mapErr(err)
		}
		return &adminOrderOut{Body: ord}, nil
	})

	type adminListDepositsIn struct {
		AppID  string `query:"app_id"`
		Query  string `query:"q"`
		Cursor string `query:"cursor"`
		Limit  int    `query:"limit"`
	}
	type depositPageOut struct {
		Body gateway.AdminDepositAccountPageView
	}
	huma.Register(hapi, huma.Operation{
		OperationID: "admin-list-deposit-accounts",
		Method:      http.MethodGet,
		Path:        "/admin/v1/deposit-accounts",
		Summary:     "Cursor-paginated list of deposit accounts with active address and credited totals",
		Tags:        []string{"Deposit Accounts"},
	}, func(ctx context.Context, in *adminListDepositsIn) (*depositPageOut, error) {
		page, err := deps.Gateway.ListAdminDepositAccounts(ctx, in.AppID, in.Query, in.Cursor, in.Limit)
		if err != nil {
			return nil, mapErr(err)
		}
		return &depositPageOut{Body: page}, nil
	})

	type receiversListOut struct {
		Body struct {
			Data []gateway.ReceiverAddressView `json:"data"`
		}
	}
	huma.Register(hapi, huma.Operation{
		OperationID: "admin-list-deposit-receivers",
		Method:      http.MethodGet,
		Path:        "/admin/v1/deposit-accounts/{id}/receivers",
		Summary:     "List active and historical rotated receiver addresses for a deposit account",
		Tags:        []string{"Deposit Accounts"},
	}, func(ctx context.Context, in *pathIDIn) (*receiversListOut, error) {
		rows, err := deps.Gateway.ListReceiversForOwner(ctx, gateway.OwnerDepositAccount, in.ID)
		if err != nil {
			return nil, mapErr(err)
		}
		out := &receiversListOut{}
		out.Body.Data = rows
		return out, nil
	})

	type adminListLinksIn struct {
		AppID string `query:"app_id"`
		Limit int    `query:"limit"`
	}
	type adminLinksListOut struct {
		Body struct {
			Data []gateway.PaymentLinkView `json:"data"`
		}
	}
	huma.Register(hapi, huma.Operation{
		OperationID: "admin-list-payment-links",
		Method:      http.MethodGet,
		Path:        "/admin/v1/payment-links",
		Summary:     "List no-code payment links",
		Tags:        []string{"Payment Links"},
	}, func(ctx context.Context, in *adminListLinksIn) (*adminLinksListOut, error) {
		rows, err := deps.Gateway.ListPaymentLinks(ctx, in.AppID, in.Limit)
		if err != nil {
			return nil, mapErr(err)
		}
		out := &adminLinksListOut{}
		out.Body.Data = rows
		return out, nil
	})

	type adminCreateLinkIn struct {
		Body struct {
			AppID          string `json:"app_id" required:"true"`
			Slug           string `json:"slug" required:"true"`
			Title          string `json:"title" required:"true"`
			Description    string `json:"description,omitempty"`
			AmountUSD      string `json:"amount_usd,omitempty"`
			CollectEmail   bool   `json:"collect_email,omitempty"`
			CollectNote    bool   `json:"collect_note,omitempty"`
			RedirectURL    string `json:"redirect_url,omitempty"`
			ExpiresMinutes int    `json:"expires_minutes,omitempty"`
		}
	}
	type adminLinkOut struct {
		Body gateway.PaymentLinkView
	}
	huma.Register(hapi, huma.Operation{
		OperationID: "admin-create-payment-link",
		Method:      http.MethodPost,
		Path:        "/admin/v1/payment-links",
		Summary:     "Create a no-code payment link from operator console",
		Tags:        []string{"Payment Links"},
	}, func(ctx context.Context, in *adminCreateLinkIn) (*adminLinkOut, error) {
		lnk, err := deps.Gateway.CreatePaymentLink(ctx, adminEmailFromCtx(ctx), clientIPFromCtx(ctx), in.Body.AppID, gateway.CreateLinkInput{
			Slug:           in.Body.Slug,
			Title:          in.Body.Title,
			Description:    in.Body.Description,
			AmountUSD:      in.Body.AmountUSD,
			CollectEmail:   in.Body.CollectEmail,
			CollectNote:    in.Body.CollectNote,
			RedirectURL:    in.Body.RedirectURL,
			ExpiresMinutes: in.Body.ExpiresMinutes,
		})
		if err != nil {
			return nil, mapErr(err)
		}
		return &adminLinkOut{Body: lnk}, nil
	})

	type toggleLinkIn struct {
		ID   string `path:"id"`
		Body struct {
			Active bool `json:"active"`
		}
	}
	huma.Register(hapi, huma.Operation{
		OperationID: "admin-toggle-payment-link",
		Method:      http.MethodPatch,
		Path:        "/admin/v1/payment-links/{id}",
		Summary:     "Enable or disable a payment link",
		Tags:        []string{"Payment Links"},
	}, func(ctx context.Context, in *toggleLinkIn) (*okOut, error) {
		if err := deps.Gateway.TogglePaymentLink(ctx, adminEmailFromCtx(ctx), clientIPFromCtx(ctx), in.ID, in.Body.Active); err != nil {
			return nil, mapErr(err)
		}
		return okResponse(), nil
	})

	// 4. Compliance: Manual Review, KYT Recheck, Quarantined Receivers
	type transferOut struct {
		Body gateway.TransferView
	}
	type approveTransferIn struct {
		ID   string `path:"id"`
		Body struct {
			Note string `json:"note" required:"true"`
		}
	}
	huma.Register(hapi, huma.Operation{
		OperationID: "admin-approve-transfer",
		Method:      http.MethodPost,
		Path:        "/admin/v1/transfers/{id}/approve",
		Summary:     "Approve a manual_review transfer (Fail-Closed high-risk confirmation)",
		Tags:        []string{"Compliance"},
	}, func(ctx context.Context, in *approveTransferIn) (*transferOut, error) {
		row, err := deps.Gateway.ApproveTransfer(ctx, adminEmailFromCtx(ctx), clientIPFromCtx(ctx), in.ID, in.Body.Note)
		if err != nil {
			return nil, mapErr(err)
		}
		return &transferOut{Body: row}, nil
	})

	type closedOrderLateReviewOut struct {
		Body gateway.ClosedOrderLateReviewView
	}
	huma.Register(hapi, huma.Operation{
		OperationID: "admin-closed-order-late-review",
		Method:      http.MethodGet,
		Path:        "/admin/v1/payment-orders/{id}/late-review",
		Summary:     "Load closed order amount, tolerance, closed reason, and all eligible clean late transfers",
		Tags:        []string{"Compliance"},
	}, func(ctx context.Context, in *pathIDIn) (*closedOrderLateReviewOut, error) {
		res, err := deps.Gateway.GetClosedOrderLateReview(ctx, in.ID)
		if err != nil {
			return nil, mapErr(err)
		}
		return &closedOrderLateReviewOut{Body: res}, nil
	})

	type resolveClosedIn struct {
		ID   string `path:"id"`
		Body struct {
			Action      string   `json:"action" enum:"fulfill,recover"`
			TransferIDs []string `json:"transfer_ids" minItems:"1"`
			Note        string   `json:"note" minLength:"1"`
		}
	}
	huma.Register(hapi, huma.Operation{
		OperationID: "admin-resolve-closed-order", Method: http.MethodPost, Path: "/admin/v1/payment-orders/{id}/resolve-closed",
		Summary: "Fulfill a closed order or recover selected late funds to the vault", Tags: []string{"Compliance"},
	}, func(ctx context.Context, in *resolveClosedIn) (*okOut, error) {
		err := deps.Gateway.ResolveClosedOrder(ctx, adminEmailFromCtx(ctx), clientIPFromCtx(ctx), in.ID, in.Body.Action, in.Body.Note, in.Body.TransferIDs)
		if err != nil {
			return nil, mapErr(err)
		}
		return okResponse(), nil
	})

	type rejectTransferIn struct {
		ID   string `path:"id"`
		Body struct {
			Note              string `json:"note" required:"true"`
			QuarantineAddress bool   `json:"quarantine_address"`
		}
	}
	huma.Register(hapi, huma.Operation{
		OperationID: "admin-reject-transfer",
		Method:      http.MethodPost,
		Path:        "/admin/v1/transfers/{id}/reject",
		Summary:     "Reject a manual_review transfer and optionally quarantine & rotate its address",
		Tags:        []string{"Compliance"},
	}, func(ctx context.Context, in *rejectTransferIn) (*transferOut, error) {
		row, err := deps.Gateway.RejectTransfer(ctx, adminEmailFromCtx(ctx), clientIPFromCtx(ctx), in.ID, in.Body.Note, in.Body.QuarantineAddress)
		if err != nil {
			return nil, mapErr(err)
		}
		return &transferOut{Body: row}, nil
	})

	type recheckKYTIn struct {
		ID   string `path:"id"`
		Body struct {
			Note string `json:"note,omitempty"`
		}
	}
	huma.Register(hapi, huma.Operation{
		OperationID: "admin-recheck-transfer-kyt",
		Method:      http.MethodPost,
		Path:        "/admin/v1/transfers/{id}/recheck-kyt",
		Summary:     "Re-run Dual Fail-Closed KYT on a kyt_error transfer",
		Tags:        []string{"Compliance"},
	}, func(ctx context.Context, in *recheckKYTIn) (*transferOut, error) {
		row, err := deps.Gateway.RecheckTransferKYT(ctx, adminEmailFromCtx(ctx), clientIPFromCtx(ctx), in.ID, in.Body.Note)
		if err != nil {
			return nil, mapErr(err)
		}
		return &transferOut{Body: row}, nil
	})

	type quarantinedListOut struct{ Body gateway.QuarantinePage }
	type quarantinedListIn struct {
		AppID  string `query:"app_id"`
		Cursor string `query:"cursor"`
		Limit  int    `query:"limit"`
	}
	huma.Register(hapi, huma.Operation{
		OperationID: "admin-list-quarantined",
		Method:      http.MethodGet,
		Path:        "/admin/v1/receivers/quarantined",
		Summary:     "List quarantined receiver addresses",
		Tags:        []string{"Compliance"},
	}, func(ctx context.Context, in *quarantinedListIn) (*quarantinedListOut, error) {
		rows, err := deps.Gateway.ListQuarantinedReceivers(ctx, in.AppID, in.Cursor, in.Limit)
		if err != nil {
			return nil, mapErr(err)
		}
		out := &quarantinedListOut{Body: rows}
		return out, nil
	})

	type rotateRcvIn struct {
		ID   string `path:"id"`
		Body struct {
			Reason string `json:"reason,omitempty"`
		}
	}
	type rotateRcvOut struct {
		Body struct {
			Previous   gateway.ReceiverAddressView `json:"previous"`
			NewAddress string                      `json:"new_address"`
		}
	}
	huma.Register(hapi, huma.Operation{
		OperationID: "admin-rotate-receiver",
		Method:      http.MethodPost,
		Path:        "/admin/v1/receivers/{id}/rotate",
		Summary:     "Retire the current address and issue a replacement",
		Tags:        []string{"Compliance"},
	}, func(ctx context.Context, in *rotateRcvIn) (*rotateRcvOut, error) {
		oldRow, newAddr, err := deps.Gateway.AdminRotateReceiver(ctx, adminEmailFromCtx(ctx), clientIPFromCtx(ctx), in.ID, in.Body.Reason)
		if err != nil {
			return nil, mapErr(err)
		}
		out := &rotateRcvOut{}
		out.Body.Previous = oldRow
		out.Body.NewAddress = newAddr
		return out, nil
	})

	// 5. Treasury / Sweeps
	type sweepSummaryOut struct {
		Body gateway.SweepSummaryView
	}
	huma.Register(hapi, huma.Operation{
		OperationID: "admin-sweep-summary",
		Method:      http.MethodGet,
		Path:        "/admin/v1/sweeps/summary",
		Summary:     "Summarize clean sweepable groups and quarantined unswept disclosure",
		Tags:        []string{"Treasury"},
	}, func(ctx context.Context, in *appScopeIn) (*sweepSummaryOut, error) {
		v, err := deps.Gateway.SweepSummary(ctx, in.AppID)
		if err != nil {
			return nil, mapErr(err)
		}
		return &sweepSummaryOut{Body: v}, nil
	})

	type listBatchesIn struct {
		AppID  string `query:"app_id"`
		Chain  string `query:"chain"`
		Status string `query:"status"`
		Limit  int    `query:"limit"`
	}
	type sweepBatchesListOut struct {
		Body struct {
			Data []gateway.SweepBatchView `json:"data"`
		}
	}
	huma.Register(hapi, huma.Operation{
		OperationID: "admin-list-sweep-batches",
		Method:      http.MethodGet,
		Path:        "/admin/v1/sweeps/batches",
		Summary:     "List sweep batches (auto and offline)",
		Tags:        []string{"Treasury"},
	}, func(ctx context.Context, in *listBatchesIn) (*sweepBatchesListOut, error) {
		rows, err := deps.Gateway.ListSweepBatches(ctx, in.AppID, in.Chain, in.Status, in.Limit)
		if err != nil {
			return nil, mapErr(err)
		}
		out := &sweepBatchesListOut{}
		out.Body.Data = rows
		return out, nil
	})

	type evidenceOut struct {
		Body gateway.SweepEvidenceView
	}
	huma.Register(hapi, huma.Operation{
		OperationID: "admin-sweep-evidence", Method: http.MethodGet,
		Path: "/admin/v1/sweeps/batches/{id}/evidence", Summary: "Compare reserved amounts with confirmed sweep events", Tags: []string{"Treasury"},
	}, func(ctx context.Context, in *pathIDIn) (*evidenceOut, error) {
		comparison, err := deps.Gateway.SweepEvidence(ctx, in.ID)
		if err != nil {
			return nil, mapErr(err)
		}
		return &evidenceOut{Body: comparison}, nil
	})

	type offlineExportIn struct {
		Body struct {
			After       string `json:"after,omitempty"`
			AppID       string `json:"app_id,omitempty"`
			Chain       string `json:"chain" required:"true"`
			TokenSymbol string `json:"token_symbol,omitempty"`
		}
	}
	type offlineExportOut struct {
		Body gateway.OfflineBatchPlan
	}
	huma.Register(hapi, huma.Operation{
		OperationID: "admin-sweep-offline-export",
		Method:      http.MethodPost,
		Path:        "/admin/v1/sweeps/offline-export",
		Summary:     "Export clean batchSweep calldata for zero-hot-key offline / Safe execution",
		Tags:        []string{"Treasury"},
	}, func(ctx context.Context, in *offlineExportIn) (*offlineExportOut, error) {
		plan, err := deps.Gateway.ExportOfflineBatch(ctx, in.Body.AppID, in.Body.Chain, in.Body.TokenSymbol, in.Body.After)
		if err != nil {
			return nil, mapErr(err)
		}
		return &offlineExportOut{Body: plan}, nil
	})

	type offlineConfirmIn struct {
		Body struct {
			Chain                   string `json:"chain" required:"true"`
			TxHash                  string `json:"tx_hash" required:"true"`
			Note                    string `json:"note,omitempty"`
			AckCrossChainQuarantine bool   `json:"ack_cross_chain_quarantine,omitempty"`
		}
	}
	type sweepBatchOut struct {
		Body gateway.SweepBatchView
	}
	type batchDetailIn struct {
		ID    string `path:"id"`
		AppID string `query:"app_id"`
	}
	huma.Register(hapi, huma.Operation{
		OperationID: "admin-sweep-details", Method: http.MethodGet,
		Path: "/admin/v1/sweeps/batches/{id}", Summary: "Inspect one batch outside the current history page", Tags: []string{"Treasury"},
	}, func(ctx context.Context, in *batchDetailIn) (*sweepBatchOut, error) {
		batch, err := deps.Gateway.AdminSweepBatch(ctx, in.AppID, in.ID)
		if err != nil {
			return nil, mapErr(err)
		}
		return &sweepBatchOut{Body: batch}, nil
	})
	huma.Register(hapi, huma.Operation{
		OperationID: "admin-sweep-offline-confirm",
		Method:      http.MethodPost,
		Path:        "/admin/v1/sweeps/offline-confirm",
		Summary:     "Verify offline sweep tx receipt via on-chain Swept events and mark matched clean transfers swept",
		Tags:        []string{"Treasury"},
	}, func(ctx context.Context, in *offlineConfirmIn) (*sweepBatchOut, error) {
		batch, err := deps.Gateway.ConfirmOfflineSweepWithInput(ctx, adminEmailFromCtx(ctx), clientIPFromCtx(ctx), gateway.ConfirmOfflineSweepInput{
			Chain:                   in.Body.Chain,
			TxHash:                  in.Body.TxHash,
			Note:                    in.Body.Note,
			AckCrossChainQuarantine: in.Body.AckCrossChainQuarantine,
		})
		if err != nil {
			return nil, mapErr(err)
		}
		return &sweepBatchOut{Body: batch}, nil
	})

	huma.Register(hapi, huma.Operation{
		OperationID: "admin-recheck-sweep-batch",
		Method:      http.MethodPost,
		Path:        "/admin/v1/sweeps/batches/{id}/recheck",
		Summary:     "Immediately re-check on-chain receipt for a pending sweep batch",
		Tags:        []string{"Treasury"},
	}, func(ctx context.Context, in *pathIDIn) (*sweepBatchOut, error) {
		b, err := deps.Gateway.RecheckSweepBatch(ctx, adminEmailFromCtx(ctx), clientIPFromCtx(ctx), in.ID)
		if err != nil {
			return nil, mapErr(err)
		}
		return &sweepBatchOut{Body: b}, nil
	})

	type resolveBatchIn struct {
		ID   string `path:"id"`
		Body struct {
			ReplacementTxHash       string `json:"replacement_tx_hash" required:"true"`
			Note                    string `json:"note" required:"true"`
			AckCrossChainQuarantine bool   `json:"ack_cross_chain_quarantine,omitempty"`
		}
	}
	huma.Register(hapi, huma.Operation{
		OperationID: "admin-resolve-sweep-batch",
		Method:      http.MethodPost,
		Path:        "/admin/v1/sweeps/batches/{id}/resolve",
		Summary:     "Verify a confirmed replacement transaction with the original sender and nonce",
		Tags:        []string{"Treasury"},
	}, func(ctx context.Context, in *resolveBatchIn) (*sweepBatchOut, error) {
		b, err := deps.Gateway.ResolveSweepBatch(ctx, adminEmailFromCtx(ctx), clientIPFromCtx(ctx), in.ID, gateway.ResolveSweepBatchInput{
			ReplacementTxHash:       in.Body.ReplacementTxHash,
			Note:                    in.Body.Note,
			AckCrossChainQuarantine: in.Body.AckCrossChainQuarantine,
		})
		if err != nil {
			return nil, mapErr(err)
		}
		return &sweepBatchOut{Body: b}, nil
	})

	// 6. Webhooks
	type listWhIn struct {
		DeliveryID string `query:"delivery_id"`
		AppID      string `query:"app_id"`
		Status     string `query:"status"`
		EventType  string `query:"event_type"`
		Cursor     string `query:"cursor"`
		Limit      int    `query:"limit"`
	}
	type webhookPageOut struct {
		Body gateway.WebhookDeliveryPageView
	}
	huma.Register(hapi, huma.Operation{
		OperationID: "admin-list-webhooks",
		Method:      http.MethodGet,
		Path:        "/admin/v1/webhooks",
		Summary:     "Cursor-paginated list of outbound webhook deliveries",
		Tags:        []string{"Webhooks"},
	}, func(ctx context.Context, in *listWhIn) (*webhookPageOut, error) {
		page, err := deps.Gateway.ListWebhookDeliveries(ctx, in.AppID, in.Status, in.EventType, in.DeliveryID, in.Cursor, in.Limit)
		if err != nil {
			return nil, mapErr(err)
		}
		return &webhookPageOut{Body: page}, nil
	})

	huma.Register(hapi, huma.Operation{
		OperationID: "admin-replay-webhook",
		Method:      http.MethodPost,
		Path:        "/admin/v1/webhooks/{id}/replay",
		Summary:     "Re-queue a webhook delivery for immediate dispatch",
		Tags:        []string{"Webhooks"},
	}, func(ctx context.Context, in *pathIDIn) (*okOut, error) {
		if err := deps.Gateway.ReplayWebhookDelivery(ctx, adminEmailFromCtx(ctx), clientIPFromCtx(ctx), in.ID); err != nil {
			return nil, mapErr(err)
		}
		return okResponse(), nil
	})

	// 7. System & Audit (strictly read-only on-chain contract inspection; zero in-console deployment)
	type chainsHealthOut struct {
		Body struct {
			Data []gateway.ChainHealthRow `json:"data"`
		}
	}
	huma.Register(hapi, huma.Operation{
		OperationID: "admin-list-chains",
		Method:      http.MethodGet,
		Path:        "/admin/v1/chains",
		Summary:     "List EVM chain status, Quorum indicators, and read-only contract addresses",
		Tags:        []string{"System"},
	}, func(ctx context.Context, _ *struct{}) (*chainsHealthOut, error) {
		rows, err := deps.Gateway.ChainHealth(ctx)
		if err != nil {
			return nil, mapErr(err)
		}
		out := &chainsHealthOut{}
		out.Body.Data = rows
		return out, nil
	})

	type sysContractsOut struct {
		Body gateway.SystemContractsView
	}
	huma.Register(hapi, huma.Operation{
		OperationID: "admin-inspect-system-contracts",
		Method:      http.MethodGet,
		Path:        "/admin/v1/system/contracts",
		Summary:     "Read-only live on-chain verification of VaultRegistry, ReceiverDeployer, token whitelists, and executor auth",
		Tags:        []string{"System"},
	}, func(ctx context.Context, _ *struct{}) (*sysContractsOut, error) {
		res, err := deps.Gateway.InspectSystemContracts(ctx)
		if err != nil {
			return nil, mapErr(err)
		}
		return &sysContractsOut{Body: res}, nil
	})

	type patchChainIn struct {
		Code string `path:"code"`
		Body struct {
			Enabled bool `json:"enabled"`
		}
	}
	huma.Register(hapi, huma.Operation{
		OperationID: "admin-patch-chain",
		Method:      http.MethodPatch,
		Path:        "/admin/v1/chains/{code}",
		Summary:     "Enable or disable an EVM chain",
		Tags:        []string{"System"},
	}, func(ctx context.Context, in *patchChainIn) (*okOut, error) {
		if err := deps.Gateway.SetChainEnabled(ctx, adminEmailFromCtx(ctx), clientIPFromCtx(ctx), in.Code, in.Body.Enabled); err != nil {
			return nil, mapErr(err)
		}
		return okResponse(), nil
	})

	type settingsOut struct {
		Body gateway.SettingsView
	}
	huma.Register(hapi, huma.Operation{
		OperationID: "admin-get-settings",
		Method:      http.MethodGet,
		Path:        "/admin/v1/settings",
		Summary:     "Get non-secret operational settings",
		Tags:        []string{"System"},
	}, func(ctx context.Context, _ *struct{}) (*settingsOut, error) {
		v, err := deps.Gateway.GetSettings(ctx)
		if err != nil {
			return nil, mapErr(err)
		}
		return &settingsOut{Body: v}, nil
	})

	type patchSettingsIn struct {
		Body struct {
			MaintenanceFreeze      *bool  `json:"maintenance_freeze,omitempty"`
			AutoSweepEnabled       *bool  `json:"auto_sweep_enabled,omitempty"`
			SweepThresholdMicroUSD *int64 `json:"sweep_threshold_micro_usd,omitempty"`
		}
	}
	huma.Register(hapi, huma.Operation{
		OperationID: "admin-patch-settings",
		Method:      http.MethodPatch,
		Path:        "/admin/v1/settings",
		Summary:     "Update non-secret operational settings",
		Tags:        []string{"System"},
	}, func(ctx context.Context, in *patchSettingsIn) (*settingsOut, error) {
		v, err := deps.Gateway.UpdateSettings(ctx, adminEmailFromCtx(ctx), clientIPFromCtx(ctx), gateway.UpdateSettingsInput{
			MaintenanceFreeze:      in.Body.MaintenanceFreeze,
			AutoSweepEnabled:       in.Body.AutoSweepEnabled,
			SweepThresholdMicroUSD: in.Body.SweepThresholdMicroUSD,
		})
		if err != nil {
			return nil, mapErr(err)
		}
		return &settingsOut{Body: v}, nil
	})

	type listAuditIn struct {
		AuditID string `query:"audit_id"`
		Action  string `query:"action"`
		Cursor  string `query:"cursor"`
		Limit   int    `query:"limit"`
	}
	type auditPageOut struct {
		Body gateway.AuditLogPageView
	}
	huma.Register(hapi, huma.Operation{
		OperationID: "admin-list-audit",
		Method:      http.MethodGet,
		Path:        "/admin/v1/audit",
		Summary:     "Cursor-paginated list of immutable audit log entries",
		Tags:        []string{"System"},
	}, func(ctx context.Context, in *listAuditIn) (*auditPageOut, error) {
		page, err := deps.Gateway.ListAuditLogs(ctx, in.Action, in.AuditID, in.Cursor, in.Limit)
		if err != nil {
			return nil, mapErr(err)
		}
		return &auditPageOut{Body: page}, nil
	})
}
