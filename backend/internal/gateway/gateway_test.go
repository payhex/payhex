package gateway_test

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/payhex/payhex/backend/internal/adapter/evm"
	"github.com/payhex/payhex/backend/internal/gateway"
	"github.com/payhex/payhex/backend/internal/kit"
	"github.com/payhex/payhex/backend/internal/store"
)

type mockKYT struct {
	res gateway.KYTResult
}

func (m *mockKYT) CheckKYT(_ context.Context, req gateway.KYTRequest) (gateway.KYTResult, error) {
	if strings.HasSuffix(strings.ToLower(req.Address), "dead") {
		return gateway.KYTResult{Status: gateway.KYTStatusFlagged, Summary: "sanctioned", Detail: `{"hit":true}`}, nil
	}
	if m.res.Status != "" {
		return m.res, nil
	}
	return gateway.KYTResult{Status: gateway.KYTStatusClean, Summary: "clean", Detail: `{}`}, nil
}

type mockDeliverer struct {
	calls []struct {
		primary string
		prev    string
		eventID string
		payload string
	}
}

func (m *mockDeliverer) Deliver(_ context.Context, _, primary, prev, eventID, payload string) (int, error) {
	m.calls = append(m.calls, struct {
		primary string
		prev    string
		eventID string
		payload string
	}{primary, prev, eventID, payload})
	return 200, nil
}

type fakeEVM struct {
	*evm.Client
	receipt gateway.TxReceiptStatus
	balRaw  string
	balErr  error
}

func (f *fakeEVM) Receipt(_ context.Context, _ gateway.EVMChainSpec, _ string) (gateway.TxReceiptStatus, error) {
	return f.receipt, nil
}

func (f *fakeEVM) Vault(context.Context, string, string, string) (string, error) {
	return testVault, nil
}

func (f *fakeEVM) Balance(_ context.Context, _, _, _ string) (string, error) {
	if f.balErr != nil {
		return "0", f.balErr
	}
	return f.balRaw, nil
}

func newTestGateway(t *testing.T, kytMock *mockKYT, whMock *mockDeliverer, evmMock gateway.EVMProvider) (*gateway.Service, *store.Store) {
	t.Helper()
	st, err := store.Open("")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	key, _ := kit.ParseMasterKey("0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef")
	cfg := kit.Config{
		PublicOrigin:   "https://pay.example.com",
		DevMode:        false,
		MasterKeyBytes: key,
		SafeOwner:      "0x5afe000000000000000000000000000000000001",
		RPCBSC:         twoProviders,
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
	if evmMock == nil {
		evmMock = &fakeEVM{Client: evm.NewClient(kit.Config{DevMode: true}), balRaw: "0"}
	}
	seedCursor(t, st)
	return gateway.NewService(st, cfg, evmMock, kytMock, whMock, nil), st
}

func TestEndToEndOrderLifecycleMetadataExpireCancelGuardAndDualSecretWebhook(t *testing.T) {
	kytM := &mockKYT{}
	whM := &mockDeliverer{}
	fe := &fakeEVM{Client: evm.NewClient(kit.Config{DevMode: true}), balRaw: "10000000000000000000"}
	svc, st := newTestGateway(t, kytM, whM, fe)
	ctx := context.Background()

	created, err := svc.CreateApp(ctx, "admin@test", "127.0.0.1", gateway.CreateAppInput{
		Name:                   "SaaS",
		HostedCheckoutEnabled:  true,
		WebhookURL:             "https://merchant.example.com/hook",
		MinDepositMicroUSD:     1_000_000,
		OrderToleranceMicroUSD: 10_000,
		AutoRotateOnQuarantine: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	// Rotate webhook secret to activate 24h dual-signature grace period
	newSec, err := svc.RotateAppWebhookSecret(ctx, "admin@test", "127.0.0.1", created.App.ID)
	if err != nil || newSec == created.WebhookSecret {
		t.Fatalf("rotate webhook secret failed: %v", err)
	}

	appRow, _ := svc.GetAppByID(ctx, created.App.ID)
	ord, err := svc.CreatePaymentOrder(ctx, appRow, gateway.CreateOrderInput{
		ExternalOrderID: "ord_100",
		AmountUSD:       "20.00",
		Metadata:        map[string]string{"plan": "pro"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if ord.Metadata["plan"] != "pro" {
		t.Fatalf("expected metadata plan=pro, got %+v", ord.Metadata)
	}

	// Partial payment of $10 -> order stays open; cancelling MUST be rejected!
	txHash1, _ := kit.RandomHex32()
	blkHash, _ := kit.RandomHex32()
	_, err = svc.IngestConfirmedTransfer(ctx, gateway.OnChainTransfer{
		Chain:          "bsc",
		TxHash:         txHash1,
		LogIndex:       0,
		BlockNumber:    100,
		BlockHash:      blkHash,
		Confirmations:  20,
		TokenSymbol:    "USDT",
		TokenContract:  evm.BSCUSDTContractHex,
		FromAddress:    "0x70997970c51812dc3a010c7d01b50e0d17dc79c8",
		ToAddress:      ord.Address,
		RawAmount:      "10000000000000000000",
		AmountMicroUSD: 10_000_000,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.CancelPaymentOrder(ctx, appRow, ord.ID); err == nil {
		t.Fatalf("expected cancelling partially-paid order to fail")
	}

	// Dispatch webhooks: verify dual-secret signing AND typed envelope with metadata!
	if err := svc.DispatchDueWebhooks(ctx); err != nil {
		t.Fatal(err)
	}
	if len(whM.calls) != 1 {
		t.Fatalf("expected 1 webhook call, got %d", len(whM.calls))
	}
	if whM.calls[0].primary != newSec || whM.calls[0].prev != created.WebhookSecret {
		t.Fatalf("expected dual-secret rotation signing, got primary=%q prev=%q", whM.calls[0].primary, whM.calls[0].prev)
	}
	var env gateway.WebhookEnvelope[gateway.OrderEventData]
	if err := json.Unmarshal([]byte(whM.calls[0].payload), &env); err != nil {
		t.Fatal(err)
	}
	if env.Type != gateway.EventOrderPartial || env.Data.Metadata["plan"] != "pro" {
		t.Fatalf("unexpected webhook envelope: %+v", env)
	}

	// Create a second unpaid order, backdate expires_at, run ExpireStaleOrders -> emits order.expired!
	ord2, err := svc.CreatePaymentOrder(ctx, appRow, gateway.CreateOrderInput{
		ExternalOrderID: "ord_exp",
		AmountUSD:       "5.00",
	})
	if err != nil {
		t.Fatal(err)
	}
	past := time.Now().UTC().Add(-10 * time.Minute).Format(time.RFC3339)
	if _, err := st.Writer.Exec(`UPDATE applications SET prev_webhook_secret_expires_at = ? WHERE id = ?`, past, appRow.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Writer.Exec(`UPDATE payment_orders SET expires_at = ? WHERE id IN (?,?)`, past, ord2.ID, ord.ID); err != nil {
		t.Fatal(err)
	}
	if err := svc.ExpireStaleOrders(ctx); err != nil {
		t.Fatal(err)
	}
	if err := svc.DispatchDueWebhooks(ctx); err != nil {
		t.Fatal(err)
	}
	if len(whM.calls) != 2 || !strings.Contains(whM.calls[1].payload, `"type":"order.expired"`) {
		t.Fatalf("expected order.expired webhook, got %+v", whM.calls)
	}

	if whM.calls[1].prev != "" || whM.calls[1].primary != newSec {
		t.Fatal("expired signing key still in use")
	}
	partial, err := svc.GetPaymentOrder(ctx, appRow, ord.ID)
	if err != nil || partial.PaidMicroUSD != 10_000_000 || partial.Status != gateway.OrderStatusOpen || partial.Address != "" || len(partial.Chains) != 0 {
		t.Fatalf("invalid partially paid order after expiry: %+v %v", partial, err)
	}

	// Single-txHash offline sweep confirmation via on-chain Swept events (no transfer_ids needed!)
	sweepTx, _ := kit.RandomHex32()
	fe.receipt = gateway.TxReceiptStatus{
		Found: true, BlockNumber: 101, BlockHash: reviewHash(t), Confirmations: 45,
		Success: true,
		SweptEvents: []gateway.SweptLogEvent{
			{
				Deployer: "0x2000000000000000000000000000000000000002",
				AppHash:  appRow.AppHashHex,
				Receiver: strings.ToLower(ord.Address),
				Token:    evm.BSCUSDTContractHex,
				Vault:    "0x4000000000000000000000000000000000000004",
				Amount:   "10000000000000000000",
			},
		},
	}
	batch, err := svc.ConfirmOfflineSweep(ctx, "admin@test", "127.0.0.1", "bsc", sweepTx)
	if err != nil {
		t.Fatalf("ConfirmOfflineSweep failed: %v", err)
	}
	if batch.Status != gateway.SweepStatusConfirmed || batch.ItemCount != 1 || batch.TotalMicroUSD != 10_000_000 {
		t.Fatalf("unexpected confirmed sweep batch: %+v", batch)
	}

	// Verify CSV export strictly honors chain + status filters!
	var buf bytes.Buffer
	if _, err := svc.ExportTransfersCSV(ctx, "", "", "", "arbitrum", "credited", &buf); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(buf.String(), txHash1) {
		t.Fatalf("expected arbitrum CSV export to exclude bsc transfer")
	}
	buf.Reset()
	if _, err := svc.ExportTransfersCSV(ctx, "", "", "", "bsc", "credited", &buf); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), txHash1) {
		t.Fatalf("expected bsc credited CSV export to include bsc transfer")
	}

	rep, err := st.VerifyInvariants(ctx)
	if err != nil || !rep.Healthy() {
		t.Fatalf("invariants violated: %+v err=%v", rep, err)
	}
}

func TestOfflineExportIsStrictlyFailClosedOnRPCError(t *testing.T) {
	fe := &fakeEVM{Client: evm.NewClient(kit.Config{DevMode: true}), balRaw: "0", balErr: context.DeadlineExceeded}
	svc, _ := newTestGateway(t, &mockKYT{}, &mockDeliverer{}, fe)
	ctx := context.Background()

	created, _ := svc.CreateApp(ctx, "admin", "127.0.0.1", gateway.CreateAppInput{Name: "App", MinDepositMicroUSD: 1_000_000})
	appRow, _ := svc.GetAppByID(ctx, created.App.ID)
	dep, _ := svc.GetOrCreateDepositAccount(ctx, appRow, "u1", nil)
	txHash, _ := kit.RandomHex32()
	blkHash, _ := kit.RandomHex32()
	_, _ = svc.IngestConfirmedTransfer(ctx, gateway.OnChainTransfer{
		Chain: "bsc", TxHash: txHash, LogIndex: 0, BlockNumber: 1, BlockHash: blkHash,
		Confirmations: 20, TokenSymbol: "USDT", TokenContract: evm.BSCUSDTContractHex,
		FromAddress: "0x70997970c51812dc3a010c7d01b50e0d17dc79c8", ToAddress: dep.Address,
		RawAmount: "5000000000000000000", AmountMicroUSD: 5_000_000,
	})

	if _, err := svc.ExportOfflineBatch(ctx, appRow.ID, "bsc", "USDT", ""); err == nil {
		t.Fatalf("expected ExportOfflineBatch to fail closed when balance RPC fails")
	}
}

func TestWebhookPlaintextNeverUsedForSigning(t *testing.T) {
	ctx := t.Context()
	deliverer := &mockDeliverer{}
	svc, db := newTestGateway(t, &mockKYT{}, deliverer, &fakeEVM{Client: evm.NewClient(kit.Config{})})
	created, err := svc.CreateApp(ctx, "admin", "", gateway.CreateAppInput{Name: "Merchant", WebhookURL: "https://merchant.example.com/hook", MinDepositMicroUSD: 1_000_000})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.RotateAppWebhookSecret(ctx, "admin", "", created.App.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Writer.Exec("UPDATE applications SET prev_webhook_secret_enc = ? WHERE id = ?", created.WebhookSecret, created.App.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SendTestWebhook(ctx, "admin", "", created.App.ID); err == nil || len(deliverer.calls) != 0 {
		t.Fatal("accepted plaintext previous key during rotation")
	}
	if _, err := db.Writer.Exec("UPDATE applications SET webhook_secret_enc = ?, prev_webhook_secret_enc = '' WHERE id = ?", created.WebhookSecret, created.App.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SendTestWebhook(ctx, "admin", "", created.App.ID); err == nil || len(deliverer.calls) != 0 {
		t.Fatal("accepted plaintext primary key")
	}
}
