package main

import (
	"bufio"
	"cmp"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/alexedwards/argon2id"
	alertadp "github.com/payhex/payhex/backend/internal/adapter/alert"
	"github.com/payhex/payhex/backend/internal/adapter/evm"
	"github.com/payhex/payhex/backend/internal/adapter/kyt"
	whadp "github.com/payhex/payhex/backend/internal/adapter/webhook"
	"github.com/payhex/payhex/backend/internal/gateway"
	"github.com/payhex/payhex/backend/internal/httpapi"
	"github.com/payhex/payhex/backend/internal/kit"
	"github.com/payhex/payhex/backend/internal/store"
	"github.com/payhex/payhex/backend/internal/webui"
	"github.com/payhex/payhex/backend/internal/worker"
	"github.com/pquerna/otp/totp"
)

var version = "1.1.1"

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo})))
	if len(os.Args) < 2 {
		printUsage()
		os.Exit(1)
	}

	var err error
	switch os.Args[1] {
	case "serve":
		err = cmdServe(false)
	case "dev":
		err = cmdServe(true)
	case "init-chain":
		err = cmdInitChain(os.Args[2:])
	case "init-admin":
		err = cmdInitAdmin(os.Args[2:])
	case "check-config":
		err = cmdCheckConfig()
	case "migrate-db":
		err = cmdMigrateDB(os.Args[2:])
	case "verify-db":
		err = cmdVerifyDB(os.Args[2:])
	case "rekey":
		err = cmdRekey(os.Args[2:])
	case "sweep-offline":
		err = cmdSweepOffline(os.Args[2:])
	case "reset-cursor":
		err = cmdResetCursor(os.Args[2:])
	case "--version", "-v", "version":
		fmt.Println("payhex " + version)
		return
	default:
		printUsage()
		os.Exit(1)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "payhex %s error: %v\n", os.Args[1], err)
		os.Exit(1)
	}
}

func printUsage() {
	fmt.Print(`PayHex — Self-hosted, KYT-first, non-custodial EVM stablecoin payment gateway

Usage:
  payhex serve           Start dual-port production servers (:8080 public/API, 127.0.0.1:8090 admin)
  payhex dev             Start zero-cost local demo mode (simulated transfers & seeded demo data)
  payhex init-chain      Zero-Foundry deterministic CREATE2 deployment, deployments.json & Safe governance JSON generator
  payhex init-admin      Generate Argon2id password hash + mandatory 2FA TOTP secret for .env
  payhex check-config    Verify immutable .env config, on-chain contracts, executor auth, and DB consistency
  payhex migrate-db      Upgrade an existing database offline after backup (--data-dir required)
  payhex verify-db       Run offline SQLite integrity check & financial invariant verification
  payhex rekey           Offline single-tx re-encryption of webhook secrets + WAL truncate
  payhex sweep-offline   Export clean batchSweep calldata JSON for zero-hot-key offline execution
  payhex reset-cursor    Reset a chain scan cursor after a CHAIN_REORG halt (audited)
`)
}

type devKYTProvider struct{}

func (devKYTProvider) CheckKYT(_ context.Context, req gateway.KYTRequest) (gateway.KYTResult, error) {
	if strings.HasSuffix(strings.ToLower(req.Address), "dead") {
		return gateway.KYTResult{
			Status:  gateway.KYTStatusFlagged,
			Summary: "dev_simulated_sanctioned",
			Detail:  `{"simulated":true,"chainalysis_hit":true}`,
		}, nil
	}
	return gateway.KYTResult{Status: gateway.KYTStatusClean, Summary: "dev_clean", Detail: `{"simulated":true}`}, nil
}

func listenAddr(addr string) (net.Listener, func(), error) {
	if strings.HasPrefix(addr, "unix://") {
		sockPath := strings.TrimPrefix(addr, "unix://")
		if err := os.MkdirAll(filepath.Dir(sockPath), 0o700); err != nil {
			return nil, nil, err
		}
		_ = os.Remove(sockPath)
		ln, err := net.Listen("unix", sockPath)
		if err != nil {
			return nil, nil, err
		}
		_ = os.Chmod(sockPath, 0o600)
		return ln, func() { _ = os.Remove(sockPath) }, nil
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, nil, err
	}
	return ln, func() {}, nil
}

// Simulated payments must never touch a live database, deployment or RPC.
func serverConfig(devMode bool) (kit.Config, error) {
	if !devMode {
		return kit.LoadConfig()
	}
	manifest := defaultDevManifest()
	key := make([]byte, 32)
	rand.Read(key)
	return kit.Config{
		DevMode: true, MasterKeyBytes: key, SafeOwner: manifest.SafeOwner, Manifest: manifest,
		PublicOrigin:  strings.TrimRight(cmp.Or(os.Getenv("PAYHEX_PUBLIC_URL"), "http://127.0.0.1:8080"), "/"),
		PublicAddr:    cmp.Or(os.Getenv("PAYHEX_PUBLIC_ADDR"), "127.0.0.1:8080"),
		AdminAddr:     cmp.Or(os.Getenv("PAYHEX_ADMIN_ADDR"), "127.0.0.1:8090"),
		AdminAuthMode: "local_totp", AdminEmail: "admin@payhex.local",
	}, nil
}

func cmdServe(devMode bool) error {
	cfg, err := serverConfig(devMode)
	if err != nil {
		return err
	}
	if !cfg.DevMode {
		if len(cfg.MasterKeyBytes) != 32 {
			return fmt.Errorf("production mode requires a 32-byte PAYHEX_ENCRYPTION_KEY (generate via `openssl rand -hex 32`)")
		}
		if _, ok := kit.NormalizeAddress(cfg.SafeOwner); !ok {
			return fmt.Errorf("production mode requires a valid 0x PAYHEX_SAFE_OWNER address")
		}
		if _, ok := cfg.CanonicalDeployment(); !ok {
			return fmt.Errorf("production mode requires a valid CREATE2 deployment manifest at PAYHEX_DEPLOYMENTS_FILE=%s (run `payhex init-chain`)", cfg.DeploymentsFile)
		}
	}
	if err := cfg.ValidateAdminAuth(); err != nil {
		return err
	}

	st, err := store.OpenWithOptions(cfg.DataDir, store.OpenOptions{DisableAutoCheckpoint: cfg.Litestream})
	if err != nil {
		return err
	}
	defer func() { _ = st.Close() }()

	alerts := alertadp.NewNotifier(cfg)
	evmClient := evm.NewClient(cfg)
	cfg.ExecutorAddress, err = evmClient.ExecutorAddress()
	if err != nil {
		return fmt.Errorf("executor configuration: %w", err)
	}
	if !cfg.DevMode {
		if err := evmClient.ValidateManifest(); err != nil {
			return err
		}
	}

	var kytClient gateway.KYTProvider = kyt.NewClient(evmClient, cfg)
	if cfg.DevMode {
		kytClient = devKYTProvider{}
	}
	whDeliverer := whadp.NewDeliverer(cfg.DevMode)
	svc := gateway.NewService(st, cfg, evmClient, kytClient, whDeliverer, alerts)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	if err := svc.VerifyWebhookKeys(ctx); err != nil {
		return err
	}
	if err := svc.VerifyDeploymentConsistency(ctx); err != nil {
		alerts.Notify(ctx, "p0", "CREATE2 deployment consistency mismatch", err.Error())
		return err
	}

	if err := st.Write(ctx).InvalidateScanHealth(ctx); err != nil {
		return err
	}
	if cfg.DevMode {
		seedDevData(ctx, cfg, svc)
	}

	runner := worker.Start(ctx, svc, alerts)

	deps := httpapi.Dependencies{
		Cfg:        cfg,
		Gateway:    svc,
		PingDB:     st.Ping,
		CheckoutFS: webui.CheckoutFS(),
		AdminFS:    webui.AdminFS(),
	}

	pubHandler, _ := httpapi.NewPublicRouter(deps)
	admHandler, _ := httpapi.NewAdminRouter(deps)

	pubLn, pubCleanup, err := listenAddr(cfg.PublicAddr)
	if err != nil {
		runner.Shutdown()
		return fmt.Errorf("listen public %s: %w", cfg.PublicAddr, err)
	}
	defer pubCleanup()

	admLn, admCleanup, err := listenAddr(cfg.AdminAddr)
	if err != nil {
		_ = pubLn.Close()
		runner.Shutdown()
		return fmt.Errorf("listen admin %s: %w", cfg.AdminAddr, err)
	}
	defer admCleanup()

	pubSrv := &http.Server{Handler: pubHandler, ReadHeaderTimeout: 10 * time.Second, WriteTimeout: 110 * time.Second, IdleTimeout: 120 * time.Second}
	admSrv := &http.Server{Handler: admHandler, ReadHeaderTimeout: 10 * time.Second, WriteTimeout: 110 * time.Second, IdleTimeout: 120 * time.Second}

	errCh := make(chan error, 2)
	go func() {
		slog.Info("payhex public server listening", "addr", cfg.PublicAddr, "dev_mode", cfg.DevMode)
		if err := pubSrv.Serve(pubLn); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- fmt.Errorf("public server: %w", err)
		}
	}()
	go func() {
		slog.Info("payhex admin server listening", "addr", cfg.AdminAddr, "auth_mode", cfg.AdminAuthMode)
		if err := admSrv.Serve(admLn); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- fmt.Errorf("admin server: %w", err)
		}
	}()

	select {
	case <-ctx.Done():
		slog.Info("shutting down gracefully...")
	case err := <-errCh:
		runner.Shutdown()
		return err
	}

	shutCtx, cancel := context.WithTimeout(context.Background(), 110*time.Second)
	defer cancel()
	_ = pubSrv.Shutdown(shutCtx)
	_ = admSrv.Shutdown(shutCtx)
	runner.Shutdown()
	return nil
}

func defaultDevManifest() *kit.DeploymentManifest {
	dep := kit.ChainDeployment{
		VaultRegistry:          "0x1000000000000000000000000000000000000001",
		ReceiverDeployer:       "0x2000000000000000000000000000000000000002",
		ReceiverImplementation: "0x3000000000000000000000000000000000000003",
		DefaultVault:           "0x4000000000000000000000000000000000000004",
	}
	chains := map[string]kit.ChainDeployment{}
	for code, cid := range map[string]uint64{"bsc": 56, "arbitrum": 42161, "base": 8453, "polygon": 137} {
		d := dep
		d.ChainID = cid
		chains[code] = d
	}
	return &kit.DeploymentManifest{
		SafeOwner: "0x5afe000000000000000000000000000000000001",
		Chains:    chains,
	}
}

func seedDevData(ctx context.Context, cfg kit.Config, svc *gateway.Service) {
	apps, err := svc.ListApps(ctx)
	if err != nil || len(apps) > 0 {
		return
	}
	created, err := svc.CreateApp(ctx, "dev:seed", "127.0.0.1", gateway.CreateAppInput{
		Name:                   "Demo Store",
		BrandName:              "Demo Pay",
		BrandAccent:            "blue",
		HostedCheckoutEnabled:  true,
		MinDepositMicroUSD:     1_000_000,
		OrderToleranceMicroUSD: 10_000,
		AutoRotateOnQuarantine: true,
	})
	if err != nil {
		return
	}
	appModel, err := svc.GetAppByID(ctx, created.App.ID)
	if err != nil {
		return
	}
	_, _ = svc.GetOrCreateDepositAccount(ctx, appModel, "usr_demo_001", map[string]string{"plan": "sandbox"})
	ord, _ := svc.CreatePaymentOrder(ctx, appModel, gateway.CreateOrderInput{
		ExternalOrderID: "demo-order-001",
		AmountUSD:       "24.99",
		ExpiresMinutes:  120,
		Metadata:        map[string]string{"sku": "pro_monthly"},
	})
	_, _ = svc.CreatePaymentLink(ctx, "dev:seed", "127.0.0.1", appModel.ID, gateway.CreateLinkInput{
		Slug:         "pro-plan",
		Title:        "Pro Subscription (Monthly)",
		Description:  "Pay with USDT or USDC.",
		AmountUSD:    "20.00",
		CollectEmail: true,
		CollectNote:  true,
	})
	slog.Info("dev demo seeded",
		"admin_url", "http://"+cfg.AdminAddr+" (admin@payhex.local / payhex-dev)",
		"demo_api_key", created.APIKey,
		"demo_checkout", ord.CheckoutURL,
		"demo_link", cfg.PublicOrigin+"/l/pro-plan",
	)
}

func cmdInitAdmin(args []string) error {
	fs := flag.NewFlagSet("init-admin", flag.ExitOnError)
	email := fs.String("email", "admin@payhex.local", "Admin login email")
	password := fs.String("password", "", "Admin password (prompted if empty)")
	_ = fs.Parse(args)

	pw := strings.TrimSpace(*password)
	if pw == "" {
		fmt.Print("Enter strong admin password (>= 12 chars recommended): ")
		reader := bufio.NewReader(os.Stdin)
		line, _ := reader.ReadString('\n')
		pw = strings.TrimSpace(line)
	}
	if len(pw) < 8 {
		return fmt.Errorf("password must be at least 8 characters")
	}

	hash, err := argon2id.CreateHash(pw, argon2id.DefaultParams)
	if err != nil {
		return err
	}
	key, err := totp.Generate(totp.GenerateOpts{
		Issuer:      "PayHex",
		AccountName: strings.TrimSpace(*email),
		SecretSize:  20,
	})
	if err != nil {
		return err
	}

	fmt.Println("\n=== PayHex Production Admin Credentials (.env) ===")
	fmt.Printf("PAYHEX_ADMIN_AUTH_MODE=local_totp\n")
	fmt.Printf("PAYHEX_ADMIN_EMAIL=%s\n", strings.TrimSpace(*email))
	fmt.Printf("PAYHEX_ADMIN_PASSWORD_HASH='%s'\n", hash)
	fmt.Printf("PAYHEX_ADMIN_TOTP_SECRET=%s\n\n", key.Secret())
	fmt.Printf("Import 2FA into 1Password / Google Authenticator / Bitwarden via URI:\n  %s\n", key.URL())
	return nil
}

func cmdCheckConfig() error {
	cfg, err := kit.LoadConfig()
	if err != nil {
		return err
	}
	if len(cfg.MasterKeyBytes) != 32 {
		return fmt.Errorf("PAYHEX_ENCRYPTION_KEY must be set and decode to 32 bytes")
	}
	if err := cfg.ValidateAdminAuth(); err != nil {
		return err
	}
	if cfg.Manifest == nil || len(cfg.Manifest.Chains) == 0 {
		return fmt.Errorf("deployment manifest not found or empty at %s", cfg.DeploymentsFile)
	}
	if _, ok := kit.NormalizeAddress(cfg.SafeOwner); !ok {
		return fmt.Errorf("PAYHEX_SAFE_OWNER must be a valid 0x EVM address")
	}
	evmClient := evm.NewClient(cfg)
	cfg.ExecutorAddress, err = evmClient.ExecutorAddress()
	if err != nil {
		return fmt.Errorf("executor configuration: %w", err)
	}
	if err := evmClient.ValidateManifest(); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	for code := range cfg.Manifest.Chains {
		spec, ok := evmClient.ChainSpec(code)
		if !ok {
			return fmt.Errorf("unsupported chain %q in deployment manifest", code)
		}
		rpcs := cfg.RPCURLsForChain(code)
		if len(rpcs) < 2 {
			return fmt.Errorf("%s: configure two independent RPC providers per deployed chain", code)
		}
		chk := evmClient.Inspect(ctx, spec, cfg.SafeOwner, cfg.ExecutorAddress)
		if chk.Error != "" || !chk.OwnerMatches || !chk.ImplementationMatches || !chk.AllTokensWhitelisted || chk.Paused {
			return fmt.Errorf("chain %s on-chain verification failed: %+v", code, chk)
		}
		if cfg.ExecutorAddress != "" && !chk.ExecutorAuthorized {
			return fmt.Errorf("chain %s: configured executor %s is NOT authorized in VaultRegistry (call VaultRegistry.setExecutor(executor, true) from Safe)", code, cfg.ExecutorAddress)
		}
		fmt.Printf("[OK] %s: registry=%s deployer=%s owner=%s paused=%v executor_ok=%v\n",
			code, chk.RegistryAddress, chk.DeployerAddress, chk.OnChainOwner, chk.Paused, chk.ExecutorAuthorized)
	}

	if _, err := os.Stat(filepath.Join(cfg.DataDir, "payhex.db")); os.IsNotExist(err) {
		fmt.Println("[WARN] no database yet, database and key checks skipped")
		return nil
	}
	st, err := store.OpenExisting(cfg.DataDir, store.OpenOptions{ReadOnly: true})
	if err != nil {
		return err
	}
	defer func() { _ = st.Close() }()
	svc := gateway.NewService(st, cfg, evmClient, nil, nil, nil)
	if err := svc.VerifyWebhookKeys(ctx); err != nil {
		return err
	}
	if err := svc.VerifyDeploymentConsistency(ctx); err != nil {
		return err
	}
	fmt.Println("[OK] configuration, executor authorization, and CREATE2 consistency verified")
	return nil
}

func cmdMigrateDB(args []string) error {
	fs := flag.NewFlagSet("migrate-db", flag.ContinueOnError)
	dataDir := fs.String("data-dir", "", "Existing PayHex SQLite directory (stop the server and back up first)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 || strings.TrimSpace(*dataDir) == "" {
		return fmt.Errorf("usage: payhex migrate-db --data-dir <directory>")
	}
	if err := store.MigrateExisting(*dataDir); err != nil {
		return err
	}
	fmt.Println("[OK] database schema is current")
	return nil
}

func cmdVerifyDB(args []string) error {
	fs := flag.NewFlagSet("verify-db", flag.ExitOnError)
	dataDir := fs.String("data-dir", cmp.Or(os.Getenv("PAYHEX_DATA_DIR"), "./data"), "PayHex SQLite data directory")
	_ = fs.Parse(args)

	st, err := store.OpenExisting(*dataDir, store.OpenOptions{ReadOnly: true})
	if err != nil {
		return err
	}
	defer func() { _ = st.Close() }()
	rep, err := st.VerifyInvariants(context.Background())
	if err != nil {
		return err
	}
	b, _ := json.MarshalIndent(rep, "", "  ")
	fmt.Println(string(b))
	if !rep.Healthy() {
		return fmt.Errorf("database invariant verification failed")
	}
	return nil
}

func cmdRekey(args []string) error {
	fs := flag.NewFlagSet("rekey", flag.ExitOnError)
	dataDir := fs.String("data-dir", cmp.Or(os.Getenv("PAYHEX_DATA_DIR"), "./data"), "PayHex SQLite data directory (ensure server is stopped)")
	oldKeyRaw := fs.String("old-key", "", "Previous 32-byte master key (hex or base64)")
	newKeyRaw := fs.String("new-key", "", "New 32-byte master key (hex or base64)")
	_ = fs.Parse(args)

	oldKey, err := kit.ParseMasterKey(*oldKeyRaw)
	if err != nil {
		return fmt.Errorf("old-key: %w", err)
	}
	newKey, err := kit.ParseMasterKey(*newKeyRaw)
	if err != nil {
		return fmt.Errorf("new-key: %w", err)
	}
	cfg, err := kit.LoadConfig()
	if err != nil {
		return err
	}
	st, err := store.OpenExisting(*dataDir, store.OpenOptions{DisableAutoCheckpoint: cfg.Litestream})
	if err != nil {
		return err
	}
	defer func() { _ = st.Close() }()
	res, err := st.RekeyWebhookSecrets(context.Background(), oldKey, newKey)
	if err != nil {
		if res.Committed && !res.WALTruncated {
			fmt.Fprintf(os.Stderr, "[WARN] COMMITTED: re-encrypted %d application webhook secrets under the NEW master key, but WAL truncation was blocked (busy=%d).\n", res.ReencryptedApps, res.Busy)
			fmt.Fprintln(os.Stderr, "[WARN] DO NOT retry with --old-key. Switch PAYHEX_ENCRYPTION_KEY to the NEW key, stop any active readers, and run a clean restart/checkpoint.")
		}
		return err
	}
	fmt.Printf("[OK] re-encrypted %d application webhook secrets under the new key and truncated WAL\n", res.ReencryptedApps)
	return nil
}

func cmdSweepOffline(args []string) error {
	fs := flag.NewFlagSet("sweep-offline", flag.ExitOnError)
	chain := fs.String("chain", "bsc", "Chain code (bsc/arbitrum/base/polygon)")
	appID := fs.String("app", "", "Optional application ID filter")
	token := fs.String("token", "", "Optional token symbol filter (USDT/USDC)")
	after := fs.String("after", "", "Resume selection after this receiver ID")
	safeJSON := fs.Bool("safe-json", false, "Output pure Safe Transaction Builder JSON ready for drag-and-drop import")
	_ = fs.Parse(args)

	cfg, err := kit.LoadConfig()
	if err != nil {
		return err
	}
	st, err := store.OpenExisting(cfg.DataDir, store.OpenOptions{ReadOnly: true})
	if err != nil {
		return err
	}
	defer func() { _ = st.Close() }()

	client := evm.NewClient(cfg)
	if err := client.ValidateManifest(); err != nil {
		return err
	}
	svc := gateway.NewService(st, cfg, client, nil, nil, nil)
	ctx := context.Background()
	if err := svc.VerifyDeploymentConsistency(ctx); err != nil {
		return err
	}
	plan, err := svc.ExportOfflineBatch(ctx, *appID, *chain, *token, *after)
	if err != nil {
		return err
	}
	var out any = plan
	if *safeJSON {
		for _, v := range plan.Skipped {
			fmt.Fprintf(os.Stderr, "Skipped %s, expected %s raw, observed %s\n", v.Address, v.Expected, v.Observed)
		}
		if plan.NextReceiver != "" {
			fmt.Fprintln(os.Stderr, "Resume with --after", plan.NextReceiver)
		}
		out = plan.SafeTxBuilder
	}
	b, _ := json.MarshalIndent(out, "", "  ")
	fmt.Println(string(b))
	return nil
}

func cmdInitChain(args []string) error {
	fs := flag.NewFlagSet("init-chain", flag.ExitOnError)
	safe := fs.String("owner", "", "Cross-chain Safe multisig or cold wallet owner address (0x...)")
	vault := fs.String("vault", "", "Default cold wallet treasury vault address (0x...)")
	executor := fs.String("executor", "", "Optional gas-only executor address to authorize in Safe governance JSON / broadcast")
	outFile := fs.String("out", "./deployments.json", "Output deployments.json path")
	chainsFlag := fs.String("chains", "bsc,arbitrum,base,polygon", "Comma-separated target chains")
	broadcast := fs.Bool("broadcast", false, "Broadcast deterministic CREATE2 deployments directly via pure Go (zero Foundry)")
	deployerKeyFile := fs.String("deployer-key-file", "", "Temporary gas-only deployer private key file (0600, required with --broadcast)")
	safeDir := fs.String("safe-dir", "", "Optional directory to write Safe Transaction Builder governance JSON files")
	_ = fs.Parse(args)

	reader := bufio.NewReader(os.Stdin)
	safeAddr := strings.TrimSpace(*safe)
	if safeAddr == "" {
		fmt.Print("Enter cross-chain Safe multisig / cold wallet OWNER address (0x...): ")
		line, _ := reader.ReadString('\n')
		safeAddr = strings.TrimSpace(line)
	}
	safeNorm, ok := kit.NormalizeAddress(safeAddr)
	if !ok {
		return fmt.Errorf("invalid owner address %q", safeAddr)
	}
	vaultAddr := strings.TrimSpace(*vault)
	if vaultAddr == "" {
		fmt.Printf("Enter default cold wallet VAULT address [default: %s]: ", kit.EIP55Checksum(safeNorm))
		line, _ := reader.ReadString('\n')
		vaultAddr = strings.TrimSpace(line)
		if vaultAddr == "" {
			vaultAddr = safeNorm
		}
	}
	vaultNorm, ok := kit.NormalizeAddress(vaultAddr)
	if !ok {
		return fmt.Errorf("invalid vault address %q", vaultAddr)
	}
	execNorm := ""
	if strings.TrimSpace(*executor) != "" {
		n, ok := kit.NormalizeAddress(*executor)
		if !ok {
			return fmt.Errorf("invalid --executor address %q", *executor)
		}
		execNorm = kit.EIP55Checksum(n)
	}

	plan, err := evm.PlanDeterministicDeployment(safeNorm, vaultNorm)
	if err != nil {
		return err
	}

	fmt.Println("\n=== PayHex Zero-Foundry Deterministic CREATE2 Plan ===")
	fmt.Printf("Compiler Spec:          %s\n", plan.CompilerSpec)
	fmt.Printf("Safe / Cold Owner:      %s\n", plan.SafeOwner)
	fmt.Printf("Default Vault:          %s\n", plan.InitialVault)
	if execNorm != "" {
		fmt.Printf("Auto-Sweep Executor:    %s\n", execNorm)
	}
	fmt.Printf("VaultRegistry:          %s\n", plan.VaultRegistry)
	fmt.Printf("ReceiverDeployer:       %s\n", plan.ReceiverDeployer)
	fmt.Printf("ReceiverImplementation: %s\n", plan.ReceiverImplementation)
	fmt.Printf("VaultRegistry SHA-256:  %s\n", evm.VaultRegistryCreationBytecodeSHA256)
	fmt.Printf("Deployer SHA-256:       %s\n\n", evm.ReceiverDeployerCreationBytecodeSHA256)

	cfg, err := kit.LoadConfigWithManifest(*outFile)
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}
	cfg.SafeOwner = plan.SafeOwner
	evmClient := evm.NewClient(cfg)
	if cfg.Manifest != nil {
		if err := evmClient.ValidateManifest(); err != nil {
			return err
		}
		current, _ := cfg.CanonicalDeployment()
		if !strings.EqualFold(current.ReceiverDeployer, plan.ReceiverDeployer) {
			return fmt.Errorf("existing deployment does not match this plan, reconcile issued addresses before deployment")
		}
	}

	selected := make([]gateway.EVMChainSpec, 0, 4)
	for _, rawCode := range strings.Split(*chainsFlag, ",") {
		c := strings.ToLower(strings.TrimSpace(rawCode))
		if c == "" {
			continue
		}
		spec, ok := evmClient.ChainSpec(c)
		if !ok {
			return fmt.Errorf("unsupported chain %q", c)
		}
		selected = append(selected, spec)
	}
	if len(selected) == 0 {
		return fmt.Errorf("no valid target chains specified in --chains")
	}

	manifest := kit.DeploymentManifest{
		SafeOwner: plan.SafeOwner,
		Chains:    map[string]kit.ChainDeployment{},
	}

	if *broadcast {
		keyPath := strings.TrimSpace(*deployerKeyFile)
		if keyPath == "" {
			return fmt.Errorf("--broadcast requires --deployer-key-file (a temporary gas-only EOA key file)")
		}
		keyBytes, err := os.ReadFile(keyPath)
		if err != nil {
			return fmt.Errorf("read deployer key file: %w", err)
		}
		privHex := strings.TrimSpace(string(keyBytes))
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()

		deployedCount := 0
		for _, ch := range selected {
			rpcs := cfg.RPCURLsForChain(ch.Code)
			if len(rpcs) == 0 {
				fmt.Printf("[SKIP] %s: PAYHEX_RPC_%s is not set\n", ch.Code, strings.ToUpper(ch.Code))
				continue
			}
			fmt.Printf("[DEPLOYING] %s (chainId=%d)...\n", ch.DisplayName, ch.ChainID)
			rep, err := evmClient.DeployContractsOnChain(ctx, ch, rpcs[0], privHex, plan.SafeOwner, plan.InitialVault, execNorm)
			if err != nil {
				return fmt.Errorf("deploy on %s: %w", ch.Code, err)
			}
			deployedCount++
			manifest.Chains[ch.Code] = kit.ChainDeployment{
				ChainID:                ch.ChainID,
				VaultRegistry:          plan.VaultRegistry,
				ReceiverDeployer:       plan.ReceiverDeployer,
				ReceiverImplementation: plan.ReceiverImplementation,
				DefaultVault:           plan.InitialVault,
			}
			fmt.Printf("[OK] %s deployed & verified! registryTx=%s deployerTx=%s whitelisted=%v executorAuth=%v\n",
				ch.Code, rep.RegistryTxHash, rep.DeployerTxHash, rep.TokensWhitelisted, rep.ExecutorAuthorized)
			if rep.NeedsSafeGovernance {
				if err := writeGovernance(*safeDir, ch, plan.VaultRegistry, execNorm); err != nil {
					return err
				}
			}
		}
		if deployedCount == 0 {
			return fmt.Errorf("no chains were deployed: configure at least one PAYHEX_RPC_<CHAIN> for --broadcast")
		}
	} else {
		for _, ch := range selected {
			manifest.Chains[ch.Code] = kit.ChainDeployment{
				ChainID:                ch.ChainID,
				VaultRegistry:          plan.VaultRegistry,
				ReceiverDeployer:       plan.ReceiverDeployer,
				ReceiverImplementation: plan.ReceiverImplementation,
				DefaultVault:           plan.InitialVault,
			}
		}
		if strings.TrimSpace(*safeDir) != "" {
			for _, ch := range selected {
				if err := writeGovernance(*safeDir, ch, plan.VaultRegistry, execNorm); err != nil {
					return err
				}
			}
		}
	}
	if cfg.Manifest != nil {
		for code, dep := range cfg.Manifest.Chains {
			if _, ok := manifest.Chains[code]; !ok {
				manifest.Chains[code] = dep
			}
		}
	}
	b, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(*outFile, append(b, '\n'), 0o644); err != nil {
		return err
	}
	fmt.Printf("\nWrote deterministic deployment manifest to %s.\n", *outFile)
	if !*broadcast {
		fmt.Println("To broadcast without Foundry, set PAYHEX_RPC_<CHAIN> and run:")
		fmt.Printf("  payhex init-chain --owner %s --vault %s --deployer-key-file ./tmp-gas.key --safe-dir ./safe-batches --broadcast\n", plan.SafeOwner, plan.InitialVault)
	} else {
		fmt.Println("Next step: verify live on-chain config with `payhex check-config` and delete your temporary deployer gas key.")
	}
	return nil
}

func cmdResetCursor(args []string) error {
	fs := flag.NewFlagSet("reset-cursor", flag.ExitOnError)
	dataDir := fs.String("data-dir", "", "PayHex SQLite data directory (defaults to PAYHEX_DATA_DIR)")
	chainCode := fs.String("chain", "", "Chain code to reset (bsc/arbitrum/base/polygon)")
	blockNum := fs.Int64("block", 0, "Block number to resume scanning from (0 = initial lookback from safe head)")
	note := fs.String("note", "", "Mandatory audit reason for resetting cursor")
	_ = fs.Parse(args)

	cfg, err := kit.LoadConfig()
	if err != nil {
		return err
	}
	dir := strings.TrimSpace(*dataDir)
	if dir == "" {
		dir = cfg.DataDir
	}
	st, err := store.OpenExisting(dir, store.OpenOptions{DisableAutoCheckpoint: cfg.Litestream})
	if err != nil {
		return err
	}
	defer func() { _ = st.Close() }()
	svc := gateway.NewService(st, cfg, nil, nil, nil, nil)
	if err := svc.ResetChainCursor(context.Background(), "cli:reset-cursor", "", *chainCode, *blockNum, *note); err != nil {
		return err
	}
	fmt.Printf("[OK] reset scan cursor for %s to block %d\n", strings.ToLower(strings.TrimSpace(*chainCode)), *blockNum)
	return nil
}

func writeGovernance(dir string, ch gateway.EVMChainSpec, registry, executor string) error {
	dir = filepath.Clean(strings.TrimSpace(dir))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	batch, err := evm.BuildSafeGovernanceBatch(ch, registry, executor)
	if err != nil {
		return err
	}
	data, err := json.MarshalIndent(batch, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "safe-governance-"+ch.Code+".json"), append(data, '\n'), 0o644)
}
