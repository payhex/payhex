package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"github.com/pquerna/otp/totp"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/payhex/payhex/backend/internal/adapter/evm"
	"github.com/payhex/payhex/backend/internal/gateway"
	"github.com/payhex/payhex/backend/internal/httpapi"
	"github.com/payhex/payhex/backend/internal/kit"
	"github.com/payhex/payhex/backend/internal/store"
)

func TestPhysicalPortIsolationAndAdminAuth(t *testing.T) {
	st, err := store.Open("")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	key, _ := kit.ParseMasterKey("0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef")
	cfg := kit.Config{
		PublicOrigin:   "https://pay.example.com",
		AdminAuthMode:  "local_totp",
		AdminEmail:     "admin@payhex.local",
		DevMode:        true,
		MasterKeyBytes: key,
		Manifest: &kit.DeploymentManifest{
			SafeOwner: "0x5afe000000000000000000000000000000000001",
			Chains: map[string]kit.ChainDeployment{
				"bsc": {
					ChainID:                56,
					VaultRegistry:          "0x1000000000000000000000000000000000000001",
					ReceiverDeployer:       "0x2000000000000000000000000000000000000002",
					ReceiverImplementation: "0x3000000000000000000000000000000000000003",
					DefaultVault:           "0x4000000000000000000000000000000000000004",
				},
			},
		},
	}
	svc := gateway.NewService(st, cfg, evm.NewClient(kit.Config{DevMode: true}), nil, nil, nil)
	deps := httpapi.Dependencies{Cfg: cfg, Gateway: svc, PingDB: st.Ping}

	pubH, _ := httpapi.NewPublicRouter(deps)
	admH, _ := httpapi.NewAdminRouter(deps)

	// 1. Public router MUST have zero /admin routes
	rec := httptest.NewRecorder()
	pubH.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/admin/v1/overview", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("public router must return 404 for /admin/v1/*, got %d", rec.Code)
	}

	// 2. Unauthenticated /admin/v1/auth/me must return 401 and NOT leak public_origin
	rec = httptest.NewRecorder()
	admH.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/admin/v1/auth/me", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "pay.example.com") {
		t.Fatalf("unauthenticated /auth/me leaked public_origin: %s", rec.Body.String())
	}

	// 3. Login in dev mode & verify session works on /admin/v1/overview
	loginReq := httptest.NewRequest(http.MethodPost, "/admin/v1/auth/login", bytes.NewBufferString(`{"email":"admin@payhex.local","password":"payhex-dev"}`))
	loginReq.Header.Set("Content-Type", "application/json")
	loginRec := httptest.NewRecorder()
	admH.ServeHTTP(loginRec, loginReq)
	if loginRec.Code != http.StatusOK {
		t.Fatalf("login failed: %d %s", loginRec.Code, loginRec.Body.String())
	}
	cookies := loginRec.Result().Cookies()
	if len(cookies) == 0 {
		t.Fatalf("expected session cookie")
	}

	ovReq := httptest.NewRequest(http.MethodGet, "/admin/v1/overview", nil)
	ovReq.AddCookie(cookies[0])
	ovRec := httptest.NewRecorder()
	admH.ServeHTTP(ovRec, ovReq)
	if ovRec.Code != http.StatusOK {
		t.Fatalf("overview failed: %d %s", ovRec.Code, ovRec.Body.String())
	}

	// 3b. CSV export requires authentication via outer protected middleware (401 without cookie, 200 with session)
	csvUnauthRec := httptest.NewRecorder()
	admH.ServeHTTP(csvUnauthRec, httptest.NewRequest(http.MethodGet, "/admin/v1/transfers/export.csv", nil))
	if csvUnauthRec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for unauthenticated CSV export, got %d", csvUnauthRec.Code)
	}
	csvReq := httptest.NewRequest(http.MethodGet, "/admin/v1/transfers/export.csv", nil)
	csvReq.AddCookie(cookies[0])
	csvRec := httptest.NewRecorder()
	admH.ServeHTTP(csvRec, csvReq)
	if csvRec.Code != http.StatusOK || !strings.HasPrefix(csvRec.Header().Get("Content-Type"), "text/csv") {
		t.Fatalf("authenticated CSV export failed: %d %s", csvRec.Code, csvRec.Header().Get("Content-Type"))
	}

	// 4. Verify public /v1/chains returns valid JSON
	chRec := httptest.NewRecorder()
	pubH.ServeHTTP(chRec, httptest.NewRequest(http.MethodGet, "/v1/chains", nil))
	if chRec.Code != http.StatusOK {
		t.Fatalf("/v1/chains failed: %d", chRec.Code)
	}
	var chBody struct {
		Data []gateway.PublicChainOption `json:"data"`
	}
	if err := json.Unmarshal(chRec.Body.Bytes(), &chBody); err != nil || len(chBody.Data) != 4 {
		t.Fatalf("expected 4 chains, got %d err=%v", len(chBody.Data), err)
	}
	_ = context.Background()
}

func TestTOTPConsumedOnceAcrossLoginsAndRestart(t *testing.T) {
	dir := t.TempDir()
	cfg := kit.Config{AdminAuthMode: "local_totp", DevMode: true, AdminEmail: "admin@example.com", AdminTOTPSecret: "JBSWY3DPEHPK3PXP"}
	code, err := totp.GenerateCode(cfg.AdminTOTPSecret, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	svc := gateway.NewService(db, cfg, nil, nil, nil, nil)
	ctx := t.Context()
	if _, err := svc.VerifyLocalAdminLogin(ctx, cfg.AdminEmail, "bad", code, ""); err == nil {
		t.Fatal("wrong password")
	}
	accepted := make(chan bool, 6)
	for range cap(accepted) {
		go func() {
			_, err := svc.VerifyLocalAdminLogin(ctx, cfg.AdminEmail, "payhex-dev", code, "")
			accepted <- err == nil
		}()
	}
	var successes int
	for range cap(accepted) {
		if <-accepted {
			successes++
		}
	}
	if successes != 1 {
		t.Fatalf("accepted %d login attempts", successes)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	svc = gateway.NewService(db, cfg, nil, nil, nil, nil)
	if _, err := svc.VerifyLocalAdminLogin(ctx, cfg.AdminEmail, "payhex-dev", code, ""); err == nil {
		t.Fatal("replayed login after restart")
	}
}
