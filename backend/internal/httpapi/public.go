package httpapi

import (
	"context"

	"net/http"
	"strings"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humago"
	"github.com/payhex/payhex/backend/internal/gateway"
	"github.com/payhex/payhex/backend/internal/kit"
)

type ctxClientIPKey struct{}

func withClientIP(trustCF bool, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := context.WithValue(r.Context(), ctxClientIPKey{}, clientIPFromRequest(r, trustCF))
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func clientIPFromCtx(ctx context.Context) string {
	if s, ok := ctx.Value(ctxClientIPKey{}).(string); ok {
		return s
	}
	return ""
}

// NewPublicRouter builds the public handler (:8080): /v1/* OpenAPI + /public/v1/* + embedded checkout SPA.
// Physically zero /admin routes are mounted on this port.
func NewPublicRouter(deps Dependencies) (http.Handler, huma.API) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {
		if deps.PingDB != nil {
			if err := deps.PingDB(r.Context()); err != nil {
				http.Error(w, "db_unhealthy", http.StatusServiceUnavailable)
				return
			}
		}
		w.Header().Set("Content-Type", "text/plain")
		_, _ = w.Write([]byte("ok"))
	})

	humaCfg := huma.DefaultConfig("PayHex API", "1.0.0")
	humaCfg.OpenAPIPath = "/v1/openapi"
	humaCfg.DocsPath = "/v1/docs"
	humaCfg.SchemasPath = "/v1/schemas"
	humaCfg.Info.Description = "Self-hosted, KYT-first, non-custodial EVM stablecoin payment gateway API."
	if origin := strings.TrimRight(strings.TrimSpace(deps.Cfg.PublicOrigin), "/"); origin != "" {
		humaCfg.Servers = []*huma.Server{
			{URL: origin, Description: "PayHex Gateway API"},
		}
	}
	humaCfg.Components.SecuritySchemes = map[string]*huma.SecurityScheme{
		"bearerAuth": {Type: "http", Scheme: "bearer", BearerFormat: "ph_live_*"},
	}

	hapi := humago.New(mux, humaCfg)
	registerPublicV1(hapi, deps)
	for path, item := range hapi.OpenAPI().Paths {
		if !strings.HasPrefix(path, "/v1/") || path == "/v1/chains" {
			continue
		}
		for _, op := range []*huma.Operation{item.Get, item.Post, item.Delete, item.Patch, item.Put} {
			if op != nil {
				op.Security = []map[string][]string{{"bearerAuth": {}}}
			}
		}
	}

	spa := serveSPA(deps.CheckoutFS)
	mux.Handle("/pay/", spa)
	mux.Handle("/l/", spa)
	mux.Handle("/assets/", spa)

	lim := newIPRateLimiter(300, 60)
	return securityHeaders(true, rateLimitMiddleware(lim, deps.Cfg.TrustCFHeaders, withClientIP(deps.Cfg.TrustCFHeaders, mux))), hapi
}

type AuthHeaders struct {
	Authorization string `header:"Authorization"`
}

func registerPublicV1(hapi huma.API, deps Dependencies) {
	// 1. Catalog: GET /v1/chains
	type chainsOut struct {
		Body struct {
			Data []gateway.PublicChainOption `json:"data"`
		}
	}
	huma.Register(hapi, huma.Operation{
		OperationID: "list-chains",
		Method:      http.MethodGet,
		Path:        "/v1/chains",
		Summary:     "List enabled EVM chains and verified native stablecoins",
		Tags:        []string{"Catalog"},
	}, func(ctx context.Context, _ *struct{}) (*chainsOut, error) {
		chains, err := deps.Gateway.PublicChains(ctx)
		if err != nil {
			return nil, mapErr(err)
		}
		out := &chainsOut{}
		out.Body.Data = chains
		return out, nil
	})

	// 2. Deposit Accounts
	type createDepIn struct {
		AuthHeaders
		Body struct {
			ExternalUserID string            `json:"external_user_id" required:"true"`
			Metadata       map[string]string `json:"metadata,omitempty"`
		}
	}
	type depOut struct {
		Body gateway.DepositAccountView
	}
	huma.Register(hapi, huma.Operation{
		OperationID: "create-deposit-account",
		Method:      http.MethodPost,
		Path:        "/v1/deposit-accounts",
		Summary:     "Idempotently create or fetch a long-lived deposit account and active EVM address",
		Tags:        []string{"Deposit Accounts"},
	}, func(ctx context.Context, in *createDepIn) (*depOut, error) {
		a, err := deps.Gateway.AuthenticateApp(ctx, extractAPIKey(in.Authorization), clientIPFromCtx(ctx))
		if err != nil {
			return nil, mapErr(err)
		}
		view, err := deps.Gateway.GetOrCreateDepositAccount(ctx, a, in.Body.ExternalUserID, in.Body.Metadata)
		if err != nil {
			return nil, mapErr(err)
		}
		return &depOut{Body: view}, nil
	})

	type idAuthIn struct {
		AuthHeaders
		ID string `path:"id"`
	}
	huma.Register(hapi, huma.Operation{
		OperationID: "get-deposit-account",
		Method:      http.MethodGet,
		Path:        "/v1/deposit-accounts/{id}",
		Summary:     "Get a deposit account, active address, and credited totals",
		Tags:        []string{"Deposit Accounts"},
	}, func(ctx context.Context, in *idAuthIn) (*depOut, error) {
		a, err := deps.Gateway.AuthenticateApp(ctx, extractAPIKey(in.Authorization), clientIPFromCtx(ctx))
		if err != nil {
			return nil, mapErr(err)
		}
		view, err := deps.Gateway.GetDepositAccount(ctx, a.ID, in.ID)
		if err != nil {
			return nil, mapErr(err)
		}
		return &depOut{Body: view}, nil
	})

	type rotateDepIn struct {
		AuthHeaders
		ID   string `path:"id"`
		Body struct {
			Reason string `json:"reason,omitempty"`
		}
	}
	huma.Register(hapi, huma.Operation{
		OperationID: "rotate-deposit-address",
		Method:      http.MethodPost,
		Path:        "/v1/deposit-accounts/{id}/rotate",
		Summary:     "Retire current deposit address and issue a fresh CREATE2 address",
		Tags:        []string{"Deposit Accounts"},
	}, func(ctx context.Context, in *rotateDepIn) (*depOut, error) {
		a, err := deps.Gateway.AuthenticateApp(ctx, extractAPIKey(in.Authorization), clientIPFromCtx(ctx))
		if err != nil {
			return nil, mapErr(err)
		}
		view, err := deps.Gateway.RotateDepositAddress(ctx, a, in.ID, in.Body.Reason)
		if err != nil {
			return nil, mapErr(err)
		}
		return &depOut{Body: view}, nil
	})

	// 3. Payment Orders
	type createOrderIn struct {
		AuthHeaders
		Body struct {
			ExternalOrderID string            `json:"external_order_id" required:"true"`
			AmountUSD       string            `json:"amount_usd" required:"true"`
			RedirectURL     string            `json:"redirect_url,omitempty"`
			ExpiresMinutes  int               `json:"expires_minutes,omitempty"`
			PayerEmail      string            `json:"payer_email,omitempty"`
			PayerNote       string            `json:"payer_note,omitempty"`
			Metadata        map[string]string `json:"metadata,omitempty"`
		}
	}
	type orderOut struct {
		Body gateway.PaymentOrderView
	}
	huma.Register(hapi, huma.Operation{
		OperationID: "create-payment-order",
		Method:      http.MethodPost,
		Path:        "/v1/payment-orders",
		Summary:     "Idempotently create a fixed-amount payment order (keyed by external_order_id)",
		Tags:        []string{"Payment Orders"},
	}, func(ctx context.Context, in *createOrderIn) (*orderOut, error) {
		a, err := deps.Gateway.AuthenticateApp(ctx, extractAPIKey(in.Authorization), clientIPFromCtx(ctx))
		if err != nil {
			return nil, mapErr(err)
		}
		view, err := deps.Gateway.CreatePaymentOrder(ctx, a, gateway.CreateOrderInput{
			ExternalOrderID: in.Body.ExternalOrderID,
			AmountUSD:       in.Body.AmountUSD,
			RedirectURL:     in.Body.RedirectURL,
			ExpiresMinutes:  in.Body.ExpiresMinutes,
			PayerEmail:      in.Body.PayerEmail,
			PayerNote:       in.Body.PayerNote,
			Metadata:        in.Body.Metadata,
		})
		if err != nil {
			return nil, mapErr(err)
		}
		return &orderOut{Body: view}, nil
	})

	huma.Register(hapi, huma.Operation{
		OperationID: "get-payment-order",
		Method:      http.MethodGet,
		Path:        "/v1/payment-orders/{id}",
		Summary:     "Get payment order status, confirmed total, and confirming transfers",
		Tags:        []string{"Payment Orders"},
	}, func(ctx context.Context, in *idAuthIn) (*orderOut, error) {
		a, err := deps.Gateway.AuthenticateApp(ctx, extractAPIKey(in.Authorization), clientIPFromCtx(ctx))
		if err != nil {
			return nil, mapErr(err)
		}
		view, err := deps.Gateway.GetPaymentOrder(ctx, a, in.ID)
		if err != nil {
			return nil, mapErr(err)
		}
		return &orderOut{Body: view}, nil
	})

	huma.Register(hapi, huma.Operation{
		OperationID: "cancel-payment-order",
		Method:      http.MethodPost,
		Path:        "/v1/payment-orders/{id}/cancel",
		Summary:     "Cancel an unpaid open payment order",
		Tags:        []string{"Payment Orders"},
	}, func(ctx context.Context, in *idAuthIn) (*orderOut, error) {
		a, err := deps.Gateway.AuthenticateApp(ctx, extractAPIKey(in.Authorization), clientIPFromCtx(ctx))
		if err != nil {
			return nil, mapErr(err)
		}
		view, err := deps.Gateway.CancelPaymentOrder(ctx, a, in.ID)
		if err != nil {
			return nil, mapErr(err)
		}
		return &orderOut{Body: view}, nil
	})

	// 4. Payment Links
	type createLinkIn struct {
		AuthHeaders
		Body struct {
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
	type linkOut struct {
		Body gateway.PaymentLinkView
	}
	huma.Register(hapi, huma.Operation{
		OperationID: "create-payment-link",
		Method:      http.MethodPost,
		Path:        "/v1/payment-links",
		Summary:     "Create a no-code reusable payment link (/l/{slug})",
		Tags:        []string{"Payment Links"},
	}, func(ctx context.Context, in *createLinkIn) (*linkOut, error) {
		a, err := deps.Gateway.AuthenticateApp(ctx, extractAPIKey(in.Authorization), clientIPFromCtx(ctx))
		if err != nil {
			return nil, mapErr(err)
		}
		lnk, err := deps.Gateway.CreatePaymentLink(ctx, "app:"+a.ID, clientIPFromCtx(ctx), a.ID, gateway.CreateLinkInput{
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
		return &linkOut{Body: lnk}, nil
	})

	type listLinksIn struct {
		AuthHeaders
		Limit int `query:"limit"`
	}
	type listLinksOut struct {
		Body struct {
			Data []gateway.PaymentLinkView `json:"data"`
		}
	}
	huma.Register(hapi, huma.Operation{
		OperationID: "list-payment-links",
		Method:      http.MethodGet,
		Path:        "/v1/payment-links",
		Summary:     "List payment links for the authenticated application",
		Tags:        []string{"Payment Links"},
	}, func(ctx context.Context, in *listLinksIn) (*listLinksOut, error) {
		a, err := deps.Gateway.AuthenticateApp(ctx, extractAPIKey(in.Authorization), clientIPFromCtx(ctx))
		if err != nil {
			return nil, mapErr(err)
		}
		rows, err := deps.Gateway.ListPaymentLinks(ctx, a.ID, in.Limit)
		if err != nil {
			return nil, mapErr(err)
		}
		out := &listLinksOut{}
		out.Body.Data = rows
		return out, nil
	})

	// 5. Transfers & Self-Service TxHash Verification
	type listTransfersIn struct {
		AuthHeaders
		Cursor string `query:"cursor"`
		Limit  int    `query:"limit"`
	}
	type transfersPageOut struct {
		Body gateway.TransferPageView
	}
	huma.Register(hapi, huma.Operation{
		OperationID: "list-transfers",
		Method:      http.MethodGet,
		Path:        "/v1/transfers",
		Summary:     "Cursor-paginated list of transfers belonging to the authenticated application",
		Tags:        []string{"Transfers"},
	}, func(ctx context.Context, in *listTransfersIn) (*transfersPageOut, error) {
		a, err := deps.Gateway.AuthenticateApp(ctx, extractAPIKey(in.Authorization), clientIPFromCtx(ctx))
		if err != nil {
			return nil, mapErr(err)
		}
		page, err := deps.Gateway.ListAppTransfers(ctx, a.ID, in.Cursor, in.Limit)
		if err != nil {
			return nil, mapErr(err)
		}
		return &transfersPageOut{Body: page}, nil
	})

	type checkTxIn struct {
		AuthHeaders
		Body struct {
			Chain  string `json:"chain" required:"true"`
			TxHash string `json:"tx_hash" required:"true"`
		}
	}
	type checkTxOut struct {
		Body gateway.CheckTxResult
	}
	huma.Register(hapi, huma.Operation{
		OperationID: "check-transfer-tx",
		Method:      http.MethodPost,
		Path:        "/v1/transfers/check",
		Summary:     "Verify a 0x transaction hash on chain for immediate confirmation status or crediting",
		Tags:        []string{"Transfers"},
	}, func(ctx context.Context, in *checkTxIn) (*checkTxOut, error) {
		a, err := deps.Gateway.AuthenticateApp(ctx, extractAPIKey(in.Authorization), clientIPFromCtx(ctx))
		if err != nil {
			return nil, mapErr(err)
		}
		res, err := deps.Gateway.CheckTx(ctx, a.ID, in.Body.Chain, in.Body.TxHash)
		if err != nil {
			return nil, mapErr(err)
		}
		return &checkTxOut{Body: res}, nil
	})

	// 6. Read-Only Compliance & Verification Tools
	type kytCheckIn struct {
		AuthHeaders
		Body struct {
			Chain   string `json:"chain" required:"true"`
			Address string `json:"address" required:"true"`
		}
	}
	type kytCheckOut struct {
		Body gateway.KYTResult
	}
	huma.Register(hapi, huma.Operation{
		OperationID: "check-address-kyt",
		Method:      http.MethodPost,
		Path:        "/v1/kyt/check",
		Summary:     "Read-only Dual Fail-Closed KYT screening for an EVM address",
		Tags:        []string{"Compliance Tools"},
	}, func(ctx context.Context, in *kytCheckIn) (*kytCheckOut, error) {
		if _, err := deps.Gateway.AuthenticateApp(ctx, extractAPIKey(in.Authorization), clientIPFromCtx(ctx)); err != nil {
			return nil, mapErr(err)
		}
		res, err := deps.Gateway.CheckAddressKYT(ctx, in.Body.Chain, in.Body.Address)
		if err != nil {
			return nil, mapErr(err)
		}
		return &kytCheckOut{Body: res}, nil
	})

	type txVerifyIn struct {
		AuthHeaders
		Body struct {
			Chain         string `json:"chain" required:"true"`
			TxHash        string `json:"tx_hash" required:"true"`
			ExpectedTo    string `json:"expected_to,omitempty"`
			ExpectedToken string `json:"expected_token,omitempty"`
			MinMicroUSD   int64  `json:"min_micro_usd,omitempty"`
		}
	}
	type txVerifyOut struct {
		Body gateway.VerifyOutboundTxResult
	}
	huma.Register(hapi, huma.Operation{
		OperationID: "verify-outbound-tx",
		Method:      http.MethodPost,
		Path:        "/v1/tx/verify",
		Summary:     "Read-only Quorum-verified check of an on-chain stablecoin transfer receipt",
		Tags:        []string{"Compliance Tools"},
	}, func(ctx context.Context, in *txVerifyIn) (*txVerifyOut, error) {
		if _, err := deps.Gateway.AuthenticateApp(ctx, extractAPIKey(in.Authorization), clientIPFromCtx(ctx)); err != nil {
			return nil, mapErr(err)
		}
		res, err := deps.Gateway.VerifyOutboundTx(ctx, in.Body.Chain, in.Body.TxHash, in.Body.ExpectedTo, in.Body.ExpectedToken, in.Body.MinMicroUSD)
		if err != nil {
			return nil, mapErr(err)
		}
		return &txVerifyOut{Body: res}, nil
	})

	// 7. Buyer-Facing Hosted Checkout & Link JSON endpoints
	type tokenIn struct {
		Token string `path:"token"`
	}
	type checkoutOut struct {
		Body gateway.PublicCheckoutView
	}
	huma.Register(hapi, huma.Operation{
		OperationID: "public-get-checkout",
		Method:      http.MethodGet,
		Path:        "/public/v1/checkout/{token}",
		Summary:     "Fetch public buyer checkout state",
		Tags:        []string{"Public Checkout"},
	}, func(ctx context.Context, in *tokenIn) (*checkoutOut, error) {
		v, err := deps.Gateway.GetPublicCheckout(ctx, in.Token)
		if err != nil {
			return nil, mapErr(err)
		}
		return &checkoutOut{Body: v}, nil
	})

	type publicCheckTxIn struct {
		Token string `path:"token"`
		Body  struct {
			Chain  string `json:"chain" required:"true"`
			TxHash string `json:"tx_hash" required:"true"`
		}
	}
	huma.Register(hapi, huma.Operation{
		OperationID: "public-check-checkout-tx",
		Method:      http.MethodPost,
		Path:        "/public/v1/checkout/{token}/check-tx",
		Summary:     "Buyer self-service transaction hash check",
		Tags:        []string{"Public Checkout"},
	}, func(ctx context.Context, in *publicCheckTxIn) (*checkoutOut, error) {
		v, err := deps.Gateway.CheckCheckoutTx(ctx, in.Token, in.Body.Chain, in.Body.TxHash)
		if err != nil {
			return nil, mapErr(err)
		}
		return &checkoutOut{Body: v}, nil
	})

	type slugIn struct {
		Slug string `path:"slug"`
	}
	type publicLinkOut struct {
		Body gateway.PublicLinkView
	}
	huma.Register(hapi, huma.Operation{
		OperationID: "public-get-link",
		Method:      http.MethodGet,
		Path:        "/public/v1/links/{slug}",
		Summary:     "Fetch public payment link details",
		Tags:        []string{"Public Checkout"},
	}, func(ctx context.Context, in *slugIn) (*publicLinkOut, error) {
		v, err := deps.Gateway.GetPublicLink(ctx, in.Slug)
		if err != nil {
			return nil, mapErr(err)
		}
		return &publicLinkOut{Body: v}, nil
	})

	type linkOrderIn struct {
		Slug string `path:"slug"`
		Body struct {
			AmountUSD string `json:"amount_usd,omitempty"`
			Email     string `json:"email,omitempty"`
			Note      string `json:"note,omitempty"`
		}
	}
	type linkOrderOut struct {
		Body struct {
			OrderID     string `json:"order_id"`
			PublicToken string `json:"public_token"`
			CheckoutURL string `json:"checkout_url"`
		}
	}
	huma.Register(hapi, huma.Operation{
		OperationID: "public-create-order-from-link",
		Method:      http.MethodPost,
		Path:        "/public/v1/links/{slug}/orders",
		Summary:     "Start a new payment order from a no-code payment link",
		Tags:        []string{"Public Checkout"},
	}, func(ctx context.Context, in *linkOrderIn) (*linkOrderOut, error) {
		ov, pubTok, err := deps.Gateway.CreateOrderFromLink(ctx, in.Slug, in.Body.AmountUSD, in.Body.Email, in.Body.Note)
		if err != nil {
			return nil, mapErr(err)
		}
		out := &linkOrderOut{}
		out.Body.OrderID = ov.ID
		out.Body.PublicToken = pubTok
		out.Body.CheckoutURL = "/pay/" + pubTok
		return out, nil
	})

	if deps.Cfg.DevMode {
		type simIn struct {
			Body struct {
				ToAddress string `json:"to_address" required:"true"`
				Chain     string `json:"chain" default:"bsc"`
				Token     string `json:"token" default:"USDT"`
				AmountUSD string `json:"amount_usd" default:"20.00"`
				Flagged   bool   `json:"flagged,omitempty"`
			}
		}
		type simOut struct {
			Body struct {
				TransferID string `json:"transfer_id"`
				Status     string `json:"status"`
				KytStatus  string `json:"kyt_status"`
			}
		}
		huma.Register(hapi, huma.Operation{
			OperationID: "dev-simulate-payment",
			Method:      http.MethodPost,
			Path:        "/public/v1/dev/simulate-payment",
			Summary:     "Local dev-mode only: simulate a confirmed stablecoin transfer",
			Tags:        []string{"Dev"},
		}, func(ctx context.Context, in *simIn) (*simOut, error) {
			micro, err := kit.ParseUSDToMicro(in.Body.AmountUSD)
			if err != nil || micro <= 0 {
				return nil, mapErr(kit.BadRequest("invalid_amount", "invalid amount_usd"))
			}
			txHash, _ := kit.RandomHex32()
			blkHash, _ := kit.RandomHex32()
			fromAddr := "0x70997970c51812dc3a010c7d01b50e0d17dc79c8"
			if in.Body.Flagged {
				fromAddr = "0x000000000000000000000000000000000000dead"
			}
			chainCode := strings.ToLower(strings.TrimSpace(in.Body.Chain))
			tokSym := strings.ToUpper(strings.TrimSpace(in.Body.Token))
			contract := ""
			var confirmations int64
			var decimals uint8 = 18
			if chains, cErr := deps.Gateway.PublicChains(ctx); cErr == nil {
				for _, ch := range chains {
					if ch.Code != chainCode {
						continue
					}
					for _, tk := range ch.Tokens {
						if strings.EqualFold(tk.Symbol, tokSym) {
							contract = tk.Contract
							decimals = tk.Decimals
							confirmations = ch.MinConfirmations
							break
						}
					}
				}
			}
			txf, err := deps.Gateway.IngestConfirmedTransfer(ctx, gateway.OnChainTransfer{
				Chain:          chainCode,
				TxHash:         txHash,
				LogIndex:       0,
				BlockNumber:    999999,
				BlockHash:      blkHash,
				Confirmations:  confirmations,
				TokenSymbol:    tokSym,
				TokenContract:  contract,
				FromAddress:    fromAddr,
				ToAddress:      in.Body.ToAddress,
				RawAmount:      kit.RawTokenAmount(micro, decimals),
				AmountMicroUSD: micro,
			})
			if err != nil {
				return nil, mapErr(err)
			}
			out := &simOut{}
			out.Body.TransferID = txf.ID
			out.Body.Status = txf.Status
			out.Body.KytStatus = txf.KytStatus
			return out, nil
		})
	}
}
