package gateway_test

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/payhex/payhex/backend/internal/adapter/evm"
	"github.com/payhex/payhex/backend/internal/gateway"
	"github.com/payhex/payhex/backend/internal/kit"
	"github.com/payhex/payhex/backend/internal/store"
)

const testVault = "0x4000000000000000000000000000000000000004"
const testDeployer = "0x2000000000000000000000000000000000000002"

type reviewProvider struct {
	*fakeEVM
	candidate    gateway.OnChainTransfer
	predictErr   error
	signedHash   string
	signedNonce  uint64
	lastMinNonce uint64
	signErr      error
	broadcasts   int
	broadcastErr error
	beforeSend   func()
	transferErr  error
}

func (e *reviewProvider) PredictReceiverAddress(deployer, implementation, appHash, salt string) (string, error) {
	if e.predictErr != nil {
		return "", e.predictErr
	}
	return e.Client.PredictReceiverAddress(deployer, implementation, appHash, salt)
}

func (e *reviewProvider) Transfers(context.Context, gateway.EVMChainSpec, string) ([]gateway.OnChainTransfer, error) {
	return []gateway.OnChainTransfer{e.candidate}, e.transferErr
}

type reviewCase struct {
	*gateway.Service
	db  *store.Store
	rpc *reviewProvider
	kyt *mockKYT
	app store.Application
	dep gateway.DepositAccountView
}

func setupReview(t *testing.T, rpcs string) *reviewCase {
	t.Helper()
	mock := &reviewProvider{fakeEVM: &fakeEVM{Client: evm.NewClient(kit.Config{}), balRaw: "0"}}
	kyt := &mockKYT{}
	db, err := store.Open("")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	key, err := kit.ParseMasterKey(strings.Repeat("01", 32))
	if err != nil {
		t.Fatal(err)
	}
	cfg := kit.Config{PublicOrigin: "https://example.com", MasterKeyBytes: key, RPCBSC: twoProviders,
		Manifest: &kit.DeploymentManifest{Chains: map[string]kit.ChainDeployment{
			"bsc": {ChainID: 56, VaultRegistry: "0x1000000000000000000000000000000000000001", ReceiverDeployer: testDeployer,
				ReceiverImplementation: "0x3000000000000000000000000000000000000003", DefaultVault: testVault}}}}
	seedCursor(t, db)
	svc := gateway.NewService(db, cfg, mock, kyt, &mockDeliverer{}, nil)
	ctx := t.Context()
	created, err := svc.CreateApp(ctx, "admin", "127.0.0.1", gateway.CreateAppInput{Name: "Merchant", MinDepositMicroUSD: 1_000_000, HostedCheckoutEnabled: true})
	if err != nil {
		t.Fatal(err)
	}
	app, err := svc.GetAppByID(ctx, created.App.ID)
	if err != nil {
		t.Fatal(err)
	}
	dep, err := svc.GetOrCreateDepositAccount(ctx, app, "buyer", nil)
	if err != nil {
		t.Fatal(err)
	}
	cfg.RPCBSC = rpcs
	svc = gateway.NewService(db, cfg, mock, kyt, &mockDeliverer{}, nil)
	return &reviewCase{svc, db, mock, kyt, app, dep}
}

func seedCursor(t *testing.T, db *store.Store) {
	t.Helper()
	now := kit.NowUTC()
	ch, err := db.Read(t.Context()).GetEVMChain(t.Context(), "bsc")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Write(t.Context()).UpdateEVMChainScanSuccess(t.Context(), store.UpdateEVMChainScanSuccessParams{FirstBlock: 90, ExpectedStartBlock: ch.ScanStartBlock, Code: "bsc", PreviousBlock: ch.LastScannedBlock, PreviousHash: ch.LastScannedHash, LastScannedBlock: 200, LastScannedHash: reviewHash(t), LastScanOkAt: &now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
}

func reviewHash(t *testing.T) string {
	t.Helper()
	hash, err := kit.RandomHex32()
	if err != nil {
		t.Fatal(err)
	}
	return hash
}

func candidateTransfer(t *testing.T, to string, dollars, block int) gateway.OnChainTransfer {
	t.Helper()
	tx := reviewHash(t)
	hash := reviewHash(t)
	return gateway.OnChainTransfer{Chain: "bsc", TxHash: tx, BlockNumber: uint64(block), BlockHash: hash, Confirmations: 45, TokenSymbol: "USDT",
		TokenContract: evm.BSCUSDTContractHex, FromAddress: "0x70997970c51812dc3a010c7d01b50e0d17dc79c8", ToAddress: to,
		AmountMicroUSD: int64(dollars) * 1_000_000, RawAmount: fmt.Sprintf("%d000000000000000000", dollars)}
}

func (c *reviewCase) ingest(t *testing.T, to string, dollars, block int) store.Transfer {
	t.Helper()
	row, err := c.IngestConfirmedTransfer(t.Context(), candidateTransfer(t, to, dollars, block))
	if err != nil {
		t.Fatal(err)
	}
	return row
}

const twoProviders = "https://a.invalid,https://b.invalid"

func TestReviewOfflineSettlementCutoff(t *testing.T) {
	c := setupReview(t, twoProviders)
	first := c.ingest(t, c.dep.Address, 10, 100)
	c.ingest(t, c.dep.Address, 5, 102)
	c.rpc.receipt = gateway.TxReceiptStatus{Found: true, Success: true, BlockNumber: 101, BlockHash: reviewHash(t), Confirmations: 45, SweptEvents: []gateway.SweptLogEvent{{
		Deployer: testDeployer, AppHash: c.app.AppHashHex, Receiver: c.dep.Address, Token: evm.BSCUSDTContractHex, Vault: testVault, Amount: first.RawAmount}}}
	hash := reviewHash(t)
	b, err := c.ConfirmOfflineSweep(t.Context(), "operator", "127.0.0.1", "bsc", hash)
	if err != nil {
		t.Fatal(err)
	}
	if b.TotalMicroUSD != 10_000_000 || b.ItemCount != 1 {
		t.Errorf("Swept 10 USDT at block 101, subsequent 5 USDT at block 102, recorded %s USD across %d transfers", b.TotalUSD, b.ItemCount)
	}
}

func TestReviewAutoSettlementWithoutEvents(t *testing.T) {
	c := setupReview(t, twoProviders)
	tx := c.ingest(t, c.dep.Address, 10, 100)
	hash := reviewHash(t)
	ctx := t.Context()
	now := kit.NowUTC()
	q := c.db.Write(ctx)
	nonce := int64(0)
	err := q.CreateSweepBatch(ctx, store.CreateSweepBatchParams{ID: "swp_1", SenderAddress: testVault, Nonce: &nonce, AppID: c.app.ID, ChainCode: "bsc", TokenSymbol: "USDT",
		TokenContract: evm.BSCUSDTContractHex, VaultAddress: testVault, Mode: "auto", TxHash: hash, TotalMicroUsd: 10_000_000,
		ItemCount: 1, Status: "pending", CreatedAt: now, UpdatedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	id := "swp_1"
	n, err := q.ReserveTransferForSweep(ctx, store.ReserveTransferForSweepParams{ID: tx.ID, SweepBatchID: &id, UpdatedAt: now})
	if err != nil || n != 1 {
		t.Fatalf("setup %d %v", n, err)
	}
	c.rpc.receipt = gateway.TxReceiptStatus{Found: true, Success: true, BlockNumber: 101, BlockHash: reviewHash(t), Confirmations: 45, Sender: testVault}
	if err := c.CheckPendingSweeps(ctx); err != nil {
		t.Fatal(err)
	}
	row, err := q.GetSweepBatchByID(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if row.Status != "pending" {
		t.Errorf("Receipt has 0 Swept events and batch is %s", row.Status)
	}
}

func TestReviewBalanceMismatch(t *testing.T) {
	for _, urls := range []string{"", twoProviders} {
		c := setupReview(t, urls)
		c.ingest(t, c.dep.Address, 10, 100)
		if p, err := c.ExportOfflineBatch(t.Context(), c.app.ID, "bsc", "USDT", ""); err == nil {
			t.Errorf("RPC configured=%v, mock balance 0, exported %s USD", urls != "", p.TotalUSD)
		}
	}
}

func TestReviewQuorum(t *testing.T) {
	for _, urls := range []string{"https://a.invalid", "https://a.invalid,https://a.invalid"} {
		c := setupReview(t, urls)
		c.rpc.candidate = candidateTransfer(t, c.dep.Address, 10, 100)
		result, err := c.VerifyOutboundTx(t.Context(), "bsc", c.rpc.candidate.TxHash, c.dep.Address, "USDT", 0)
		if err == nil && result.Verified {
			t.Errorf("%s: verified=%v", urls, result.Verified)
		}
	}
}

func TestReviewKYTError(t *testing.T) {
	c := setupReview(t, twoProviders)
	c.kyt.res = gateway.KYTResult{Status: "error", Summary: "unavailable", Detail: "{}"}
	tx := c.ingest(t, c.dep.Address, 10, 100)
	if tx.Status != "manual_review" {
		t.Fatalf("unexpected %s", tx.Status)
	}
	if v, err := c.ApproveTransfer(t.Context(), "operator", "127.0.0.1", tx.ID, "review"); err == nil && v.Status == "credited" {
		t.Errorf("kyt=%s status=%s", v.KytStatus, v.Status)
	}
}

func TestReviewPermanentQuarantine(t *testing.T) {
	c := setupReview(t, twoProviders)
	c.kyt.res = gateway.KYTResult{Status: "flagged", Summary: "flagged", Detail: "{}"}
	tx := c.ingest(t, c.dep.Address, 10, 100)
	if tx.KytStatus != "flagged" || tx.Status != "manual_review" {
		t.Fatal("expected a flagged transfer in review")
	}
	before, err := c.db.Read(t.Context()).GetReceiverAddressByID(t.Context(), tx.ReceiverID)
	if err != nil || before.QuarantinedAt == nil {
		t.Fatalf("expected quarantine before test: %v", err)
	}
	if _, err := c.db.Writer.Exec("UPDATE receiver_addresses SET quarantined_at=NULL WHERE id=?", tx.ReceiverID); err == nil {
		t.Fatal("quarantine can be removed")
	}
}

func TestReviewOneOrderPaidEvent(t *testing.T) {
	c := setupReview(t, twoProviders)
	ctx := t.Context()
	order, err := c.CreatePaymentOrder(ctx, c.app, gateway.CreateOrderInput{ExternalOrderID: "test1", AmountUSD: "10"})
	if err != nil {
		t.Fatal(err)
	}
	c.ingest(t, order.Address, 10, 100)
	extra := c.ingest(t, order.Address, 5, 101)
	if _, err := c.ApproveTransfer(ctx, "operator", "127.0.0.1", extra.ID, "extra"); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := c.db.Reader.QueryRow("SELECT count(*) FROM webhook_deliveries WHERE event_type='order.paid'").Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Errorf("one order, %d distinct order.paid events", count)
	}
}

func TestReviewOrderAndAddressAtomicity(t *testing.T) {
	c := setupReview(t, twoProviders)
	c.rpc.predictErr = fmt.Errorf("simulated receiver derivation failure")
	ctx := t.Context()
	_, err := c.CreatePaymentOrder(ctx, c.app, gateway.CreateOrderInput{ExternalOrderID: "atomic-order", AmountUSD: "20.00"})
	if err == nil {
		t.Fatal("expected address derivation failure")
	}
	_, err = c.db.Read(ctx).GetPaymentOrderByExternalID(ctx, store.GetPaymentOrderByExternalIDParams{AppID: c.app.ID, ExternalOrderID: "atomic-order"})
	if err == nil {
		t.Error("payment order committed without a receiver after address derivation failed")
	} else if !store.IsNotFound(err) {
		t.Fatal(err)
	}
}

func TestReviewClosedCheckout(t *testing.T) {
	c := setupReview(t, twoProviders)
	ctx := t.Context()
	order, err := c.CreatePaymentOrder(ctx, c.app, gateway.CreateOrderInput{ExternalOrderID: "closed-order", AmountUSD: "20.00"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.CancelPaymentOrder(ctx, c.app, order.ID); err != nil {
		t.Fatal(err)
	}
	row, err := c.db.Read(ctx).GetPaymentOrderByID(ctx, order.ID)
	if err != nil {
		t.Fatal(err)
	}
	view, err := c.GetPublicCheckout(ctx, row.PublicToken)
	if err != nil {
		t.Fatal(err)
	}
	if view.Status != "closed" || view.Address != "" {
		t.Errorf("checkout status=%s, expired=%t, address present=%t", view.Status, view.Expired, view.Address != "")
	}
}

// Controls check useful behavior that should be preserved when rules are tightened.
func TestReviewControlTwoSourcesAgree(t *testing.T) {
	c := setupReview(t, twoProviders)
	c.rpc.candidate = candidateTransfer(t, c.dep.Address, 10, 100)
	v, err := c.VerifyOutboundTx(t.Context(), "bsc", c.rpc.candidate.TxHash, c.dep.Address, "USDT", 0)
	if err != nil || !v.Verified {
		t.Fatalf("matching independent responses: %+v, %v", v, err)
	}
}

func TestReviewControlDuplicateTransfer(t *testing.T) {
	c := setupReview(t, twoProviders)
	tx := candidateTransfer(t, c.dep.Address, 10, 100)
	ctx := t.Context()
	first, err := c.IngestConfirmedTransfer(ctx, tx)
	if err != nil {
		t.Fatal(err)
	}
	again, err := c.IngestConfirmedTransfer(ctx, tx)
	if err != nil {
		t.Fatal(err)
	}
	var count int
	if err := c.db.Reader.QueryRow("SELECT count(*) FROM webhook_deliveries WHERE event_type='deposit.credited'").Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 1 || again.ID != first.ID {
		t.Fatalf("duplicate transfer got ids %q and %q with %d logical credits", first.ID, again.ID, count)
	}
}

func (p *reviewProvider) SignSweep(_ context.Context, _ gateway.EVMChainSpec, _ string, minNonce uint64, _ gateway.BatchSweepCall) (gateway.SignedSweepTx, error) {
	p.lastMinNonce = minNonce
	if p.signErr != nil {
		return gateway.SignedSweepTx{}, p.signErr
	}
	nonce := p.signedNonce
	if nonce == 0 {
		nonce = max(uint64(7), minNonce)
	}
	return gateway.SignedSweepTx{TxHash: p.signedHash, Nonce: nonce}, nil
}

func (p *reviewProvider) Broadcast(context.Context, string, gateway.SignedSweepTx) error {
	p.broadcasts++
	if p.beforeSend != nil {
		p.beforeSend()
	}
	return p.broadcastErr
}

func (c *reviewCase) receipt(t *testing.T, tx store.Transfer) gateway.TxReceiptStatus {
	t.Helper()
	return gateway.TxReceiptStatus{Found: true, Success: true, BlockNumber: 101, BlockHash: reviewHash(t), Confirmations: 45, Sender: testVault, Nonce: 7,
		SweptEvents: []gateway.SweptLogEvent{{LogIndex: 3, Deployer: testDeployer, AppHash: c.app.AppHashHex, Receiver: c.dep.Address, Token: evm.BSCUSDTContractHex, Vault: testVault, Amount: tx.RawAmount}}}
}

func TestSweepWithinBlockAndAmbiguousEvidence(t *testing.T) {
	c := setupReview(t, twoProviders)
	ctx := t.Context()
	first := c.ingest(t, c.dep.Address, 10, 101)
	next := candidateTransfer(t, c.dep.Address, 5, 101)
	next.BlockHash = first.BlockHash
	next.LogIndex = 5
	later, err := c.IngestConfirmedTransfer(ctx, next)
	if err != nil {
		t.Fatal(err)
	}
	hash := reviewHash(t)
	for name, change := range map[string]func(*gateway.TxReceiptStatus){
		"low confirmations": func(r *gateway.TxReceiptStatus) { r.Confirmations = 1 },
		"different block":   func(r *gateway.TxReceiptStatus) { r.BlockHash = reviewHash(t) },
		"cursor behind":     func(r *gateway.TxReceiptStatus) { r.BlockNumber = 201 },
		"wrong vault":       func(r *gateway.TxReceiptStatus) { r.SweptEvents[0].Vault = testDeployer },
		"unknown deployer":  func(r *gateway.TxReceiptStatus) { r.SweptEvents[0].Deployer = testVault },
		"wrong application": func(r *gateway.TxReceiptStatus) { r.SweptEvents[0].AppHash = reviewHash(t) },
		"wrong token":       func(r *gateway.TxReceiptStatus) { r.SweptEvents[0].Token = testVault },
		"wrong amount":      func(r *gateway.TxReceiptStatus) { r.SweptEvents[0].Amount = "7" },
		"duplicate": func(r *gateway.TxReceiptStatus) {
			extra := r.SweptEvents[0]
			extra.LogIndex++
			r.SweptEvents = append(r.SweptEvents, extra)
		},
	} {
		c.rpc.receipt = c.receipt(t, first)
		c.rpc.receipt.BlockHash = first.BlockHash
		change(&c.rpc.receipt)
		if _, err := c.ConfirmOfflineSweep(ctx, "operator", "", "bsc", hash); err == nil {
			t.Fatalf("accepted %s", name)
		}
	}
	c.rpc.receipt = c.receipt(t, first)
	c.rpc.receipt.BlockHash = first.BlockHash
	for range 2 {
		b, err := c.ConfirmOfflineSweep(ctx, "operator", "", "bsc", hash)
		if err != nil || b.ItemCount != 1 || b.TotalMicroUSD != 10_000_000 {
			t.Fatalf("invalid reconciliation %+v %v", b, err)
		}
	}
	row, err := c.db.Read(ctx).GetTransferByID(ctx, later.ID)
	if err != nil || row.SweepBatchID != nil || row.SweptAt != nil {
		t.Fatalf("later transfer affected: %v", err)
	}
}

func TestSweepSelectionByReceiver(t *testing.T) {
	c := setupReview(t, twoProviders)
	for range 501 {
		c.ingest(t, c.dep.Address, 1, 100)
	}
	ctx := t.Context()
	for _, bal := range []string{"500000000000000000000", "502000000000000000000", "unknown"} {
		c.rpc.balRaw = bal
		if _, err := c.ExportOfflineBatch(ctx, "", "bsc", "", ""); err == nil {
			t.Fatalf("accepted balance %s", bal)
		}
	}
	c.rpc.balRaw = "501000000000000000000"
	plan, err := c.ExportOfflineBatch(ctx, "", "bsc", "", "")
	if err != nil || plan.TransferCount != 501 || plan.ReceiverCount != 1 || plan.Call.ExpectedAmounts[0] != c.rpc.balRaw {
		t.Fatalf("truncated plan: %+v %v", plan, err)
	}
	c = setupReview(t, twoProviders)
	for i := range 33 {
		account, err := c.GetOrCreateDepositAccount(ctx, c.app, fmt.Sprint(i), nil)
		if err != nil {
			t.Fatal(err)
		}
		c.ingest(t, account.Address, 1, 100)
	}
	c.rpc.balRaw = "1000000000000000000"
	plan, err = c.ExportOfflineBatch(ctx, c.app.ID, "bsc", "USDT", "")
	if err != nil || plan.ReceiverCount != 32 || len(plan.Call.ExpectedAmounts) != 32 {
		t.Fatalf("unexpected receiver limit: %d %v", plan.ReceiverCount, err)
	}
}

func TestPersistBeforeBroadcastAndRecovery(t *testing.T) {
	for _, outcome := range []string{"confirmed", "reverted", "replacement", "interrupted"} {
		t.Run(outcome, func(t *testing.T) {
			ctx := t.Context()
			c := setupReview(t, twoProviders)
			tx := c.ingest(t, c.dep.Address, 80, 100)
			cfg := kit.Config{ExecutorAddress: testVault, RPCBSC: twoProviders, Manifest: &kit.DeploymentManifest{Chains: map[string]kit.ChainDeployment{"bsc": {ChainID: 56, VaultRegistry: testVault, DefaultVault: testVault, ReceiverDeployer: testDeployer, ReceiverImplementation: testVault}}}}
			svc := gateway.NewService(c.db, cfg, c.rpc, c.kyt, &mockDeliverer{}, nil)
			c.rpc.balRaw = tx.RawAmount
			c.rpc.signedHash = reviewHash(t)
			c.rpc.broadcastErr = context.DeadlineExceeded
			var batchID string
			c.rpc.beforeSend = func() {
				row, err := c.db.Read(ctx).GetTransferByID(ctx, tx.ID)
				if err != nil || row.SweepBatchID == nil || row.SweptAt != nil || row.SweptTxHash != "" {
					t.Fatalf("missing durable reservation %v", err)
				}
				batchID = *row.SweepBatchID
				if outcome == "interrupted" {
					panic("interrupted")
				}
			}
			func() {
				defer func() {
					if v := recover(); v != nil && v != "interrupted" {
						panic(v)
					}
				}()
				if err := svc.RunAutoSweepTick(ctx); err == nil {
					t.Fatal("lost broadcast response was suppressed")
				}
			}()
			if batchID == "" {
				t.Fatal("broadcast not reached")
			}
			if outcome == "interrupted" {
				// Restore a consistent snapshot into a new process-equivalent connection pool.
				dir := t.TempDir()
				if _, err := c.db.Writer.Exec("VACUUM INTO ?", filepath.Join(dir, "payhex.db")); err != nil {
					t.Fatal(err)
				}
				restored, err := store.Open(dir)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { restored.Close() })
				report, err := restored.VerifyInvariants(ctx)
				if err != nil || !report.Healthy() {
					t.Fatalf("invalid snapshot: %+v %v", report, err)
				}
				c.db = restored
				svc = gateway.NewService(restored, cfg, c.rpc, c.kyt, &mockDeliverer{}, nil)
			}
			if err := svc.CheckPendingSweeps(ctx); err != nil {
				t.Fatal(err)
			}
			if err := svc.RunAutoSweepTick(ctx); err != nil || c.rpc.broadcasts != 1 {
				t.Fatalf("unexpected rebroadcast %v", err)
			}
			c.rpc.receipt = c.receipt(t, tx)
			c.rpc.receipt.SweptEvents[0].Amount = "42"
			if _, err := svc.RecheckSweepBatch(ctx, "admin", "", batchID); err == nil {
				t.Fatal("amount mismatch accepted")
			}
			diff, err := svc.SweepEvidence(ctx, batchID)
			if err != nil || diff.Status != "confirmed" || len(diff.Data) != 1 || diff.Data[0].ExpectedRaw != tx.RawAmount || len(diff.Data[0].ObservedRaw) != 1 || diff.Data[0].ObservedRaw[0] != "42" {
				t.Fatalf("incorrect comparison: %+v %v", diff, err)
			}
			c.rpc.receipt = c.receipt(t, tx)
			expected := c.rpc.signedHash
			if outcome == "replacement" {
				expected = reviewHash(t)
				in := gateway.ResolveSweepBatchInput{ReplacementTxHash: expected, Note: "on-chain replacement"}
				c.rpc.receipt.Nonce++
				if _, err := svc.ResolveSweepBatch(ctx, "admin", "", batchID, in); err == nil {
					t.Fatal("different nonce accepted")
				}
				c.rpc.receipt.Nonce--
				if _, err := svc.ResolveSweepBatch(ctx, "admin", "", batchID, in); err != nil {
					t.Fatal(err)
				}
			} else if outcome == "reverted" {
				c.rpc.receipt.Success = false
				c.rpc.receipt.SweptEvents = nil
			}
			if err := svc.CheckPendingSweeps(ctx); err != nil {
				t.Fatal(err)
			}
			row, err := c.db.Read(ctx).GetTransferByID(ctx, tx.ID)
			if err != nil {
				t.Fatal(err)
			}
			if outcome == "reverted" {
				if row.SweepBatchID != nil || row.SweptAt != nil {
					t.Fatal("revert did not release reservation")
				}
			} else if row.SweptAt == nil || row.SweptTxHash != expected {
				t.Fatalf("wrong settlement: %s", row.SweptTxHash)
			}
		})
	}
}

func TestRetiredAddressAndSmallTransfers(t *testing.T) {
	c := setupReview(t, twoProviders)
	ctx := t.Context()
	first := c.ingest(t, c.dep.Address, 10, 100)
	next, err := c.RotateDepositAddress(ctx, c.app, c.dep.ID, "normal rotation")
	if err != nil || next.Address == c.dep.Address || next.QuarantinedPrevious {
		t.Fatalf("rotation: %+v %v", next, err)
	}
	c.rpc.balRaw = first.RawAmount
	if _, err := c.ExportOfflineBatch(ctx, "", "bsc", "", ""); err != nil {
		t.Fatal(err)
	}
	late := c.ingest(t, c.dep.Address, 2, 101)
	if late.ManualReason != "address_retired" {
		t.Fatal(late.ManualReason)
	}
	c.kyt.res = gateway.KYTResult{Status: "error", Detail: "{}"}
	small := candidateTransfer(t, next.Address, 1, 102)
	small.RawAmount = "500000000000000000"
	small.AmountMicroUSD = 500000
	row, err := c.IngestConfirmedTransfer(ctx, small)
	if err != nil || row.ManualReason != "kyt_error" {
		t.Fatalf("small transfer bypassed screening: %v", err)
	}
	rows, err := c.ListTransfers(ctx, "manual_review", "", "", "", "", 10)
	if err != nil || len(rows.Data) != 2 {
		t.Fatalf("review queue %v", err)
	}
	for _, v := range rows.Data {
		if v.CanApprove != (v.ID == late.ID) {
			t.Fatal("wrong approval permission")
		}
	}
	c.kyt.res = gateway.KYTResult{}
	result, err := c.RecheckTransferKYT(ctx, "admin", "", row.ID, "retry")
	if err != nil || result.Status != "below_minimum" {
		t.Fatalf("rescreen: %v", err)
	}
}

func TestCheckoutScopeAndChainHalt(t *testing.T) {
	c := setupReview(t, twoProviders)
	ctx := t.Context()
	order, err := c.CreatePaymentOrder(ctx, c.app, gateway.CreateOrderInput{ExternalOrderID: "one", AmountUSD: "15"})
	if err != nil {
		t.Fatal(err)
	}
	dbOrder, err := c.db.Read(ctx).GetPaymentOrderByID(ctx, order.ID)
	if err != nil {
		t.Fatal(err)
	}
	c.rpc.candidate = candidateTransfer(t, c.dep.Address, 2, 100)
	if _, err := c.CheckCheckoutTx(ctx, dbOrder.PublicToken, "bsc", c.rpc.candidate.TxHash); err == nil {
		t.Fatal("unrelated recipient accepted")
	}
	c.rpc.transferErr = gateway.ErrRPCDisagreement
	if _, err := c.VerifyOutboundTx(ctx, "bsc", c.rpc.candidate.TxHash, "", "", 0); err == nil {
		t.Fatal("RPC conflict ignored")
	}
	if ch, err := c.db.Read(ctx).GetEVMChain(ctx, "bsc"); err != nil || ch.LastScanError != "" {
		t.Fatalf("read-only verification changed scanner: %v %s", err, ch.LastScanError)
	}
	if err := c.ScanAllChains(ctx); err != nil {
		t.Fatal(err)
	}
	seedCursor(t, c.db)
	view, err := c.GetPublicCheckout(ctx, dbOrder.PublicToken)
	if err != nil || view.Address != "" || len(view.Chains) > 0 {
		t.Fatalf("halted network still payable: %v", err)
	}
}

func TestConfirmedTransferConflictHaltsCredits(t *testing.T) {
	c := setupReview(t, twoProviders)
	ctx := t.Context()
	tx := candidateTransfer(t, c.dep.Address, 10, 100)
	if _, err := c.IngestConfirmedTransfer(ctx, tx); err != nil {
		t.Fatal(err)
	}
	tx.Confirmations++
	if _, err := c.IngestConfirmedTransfer(ctx, tx); err != nil {
		t.Fatal(err)
	}
	tx.BlockHash = reviewHash(t)
	if _, err := c.IngestConfirmedTransfer(ctx, tx); err == nil {
		t.Fatal("conflicting confirmed log accepted")
	}
	if _, err := c.IngestConfirmedTransfer(ctx, candidateTransfer(t, c.dep.Address, 1, 101)); err == nil {
		t.Fatal("new credit after conflict")
	}
}

func (e *reviewProvider) Inspect(context.Context, gateway.EVMChainSpec, string, string) gateway.ChainContractStatus {
	return gateway.ChainContractStatus{OwnerMatches: true, ImplementationMatches: true, AllTokensWhitelisted: true}
}

func (e *reviewProvider) Scan(context.Context, gateway.EVMChainSpec, uint64, string, func() ([]string, error)) (gateway.ScanResult, error) {
	return gateway.ScanResult{}, fmt.Errorf("%w: CHAIN_REORG", gateway.ErrRPCDisagreement)
}

func TestScanConflictPersists(t *testing.T) {
	c := setupReview(t, twoProviders)
	ctx := t.Context()
	if err := c.ScanAllChains(ctx); err != nil {
		t.Fatal(err)
	}
	seedCursor(t, c.db)
	ch, err := c.db.Read(ctx).GetEVMChain(ctx, "bsc")
	if err != nil || ch.LastScannedBlock != 200 || !strings.HasPrefix(ch.LastScanError, "RPC_DISAGREEMENT") {
		t.Fatalf("lost scan halt: %+v %v", ch, err)
	}
}

func TestPaymentSettingsFailClosed(t *testing.T) {
	c := setupReview(t, twoProviders)
	ctx := t.Context()
	if err := c.db.SetSetting(ctx, gateway.SettingMaintenanceFreeze, "true"); err != nil {
		t.Fatal(err)
	}
	rows, err := c.ChainHealth(ctx)
	if err != nil || len(rows) == 0 {
		t.Fatal("missing chain health", err)
	}
	for _, ch := range rows {
		if ch.Payable {
			t.Fatal("frozen chain advertised")
		}
	}
	if err := c.db.SetSetting(ctx, gateway.SettingMaintenanceFreeze, "invalid"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.CreatePaymentOrder(ctx, c.app, gateway.CreateOrderInput{ExternalOrderID: "blocked", AmountUSD: "10"}); err == nil {
		t.Fatal("order created with unknown maintenance state")
	}
}

func TestDeploymentConsistencyChecksAllReceivers(t *testing.T) {
	c := setupReview(t, twoProviders)
	ctx := t.Context()
	if _, err := c.GetOrCreateDepositAccount(ctx, c.app, "another", nil); err != nil {
		t.Fatal(err)
	}
	if err := c.VerifyDeploymentConsistency(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := c.db.Writer.Exec("UPDATE receiver_addresses SET salt_hex=? WHERE id=(SELECT max(id) FROM receiver_addresses)", reviewHash(t)); err != nil {
		t.Fatal(err)
	}
	if err := c.VerifyDeploymentConsistency(ctx); err == nil {
		t.Fatal("corrupt second receiver passed deployment verification")
	}
}

func TestCheckTxPendingScopeAndDelayedConfirmation(t *testing.T) {
	c := setupReview(t, twoProviders)
	ctx := t.Context()
	for i := range 2 {
		c.rpc.candidate = candidateTransfer(t, c.dep.Address, 5, 201+i)
		c.rpc.candidate.Confirmations = 1
		result, err := c.CheckTx(ctx, c.app.ID, "bsc", c.rpc.candidate.TxHash)
		if err != nil || len(result.PendingTransfers) != 1 || result.PendingTransfers[0].TxHash != c.rpc.candidate.TxHash {
			t.Fatalf("result included another pending transfer: %+v %v", result, err)
		}
	}
	tx := c.rpc.candidate
	tx.Confirmations = 45
	if _, err := c.IngestConfirmedTransfer(ctx, tx); err != nil {
		t.Fatal(err)
	}
	result, err := c.CheckTx(ctx, c.app.ID, "bsc", tx.TxHash)
	if err != nil || len(result.PendingTransfers) != 0 || len(result.MatchedTransfers) != 1 {
		t.Fatalf("late read recreated a pending transfer: %+v %v", result, err)
	}
}

type recordAlert struct {
	severity string
	title    string
	detail   string
}

type recordingAlerter struct {
	alerts []recordAlert
}

func (a *recordingAlerter) Notify(_ context.Context, severity, title, detail string) {
	a.alerts = append(a.alerts, recordAlert{severity: severity, title: title, detail: detail})
}

type debounceScanProvider struct {
	*fakeEVM
	scanErr error
	block   uint64
}

func (p *debounceScanProvider) Inspect(context.Context, gateway.EVMChainSpec, string, string) gateway.ChainContractStatus {
	return gateway.ChainContractStatus{OwnerMatches: true, ImplementationMatches: true, AllTokensWhitelisted: true}
}

func (p *debounceScanProvider) Scan(context.Context, gateway.EVMChainSpec, uint64, string, func() ([]string, error)) (gateway.ScanResult, error) {
	if p.scanErr != nil {
		return gateway.ScanResult{}, p.scanErr
	}
	p.block++
	return gateway.ScanResult{FromBlock: p.block, Block: p.block, Hash: fmt.Sprintf("0x%064x", p.block)}, nil
}

func TestScannerAlertDebounceAndImmediateP0(t *testing.T) {
	ctx := t.Context()
	db, err := store.Open("")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	key, err := kit.ParseMasterKey(strings.Repeat("01", 32))
	if err != nil {
		t.Fatal(err)
	}
	cfg := kit.Config{
		PublicOrigin:   "https://example.com",
		MasterKeyBytes: key,
		RPCBSC:         twoProviders,
		Manifest: &kit.DeploymentManifest{Chains: map[string]kit.ChainDeployment{
			"bsc": {
				ChainID:                56,
				VaultRegistry:          "0x1000000000000000000000000000000000000001",
				ReceiverDeployer:       testDeployer,
				ReceiverImplementation: "0x3000000000000000000000000000000000000003",
				DefaultVault:           testVault,
			},
		}},
	}
	seedCursor(t, db)
	prov := &debounceScanProvider{fakeEVM: &fakeEVM{Client: evm.NewClient(kit.Config{}), balRaw: "0"}, block: 200}
	al := &recordingAlerter{}
	svc := gateway.NewService(db, cfg, prov, &mockKYT{}, &mockDeliverer{}, al)

	// 1. Transient P1 failures #1 and #2 stay silent; #3 alerts; #4 is suppressed by cooldown.
	prov.scanErr = fmt.Errorf("two independent RPC responses required")
	for i := 1; i <= 2; i++ {
		if err := svc.ScanAllChains(ctx); err != nil {
			t.Fatal(err)
		}
		if len(al.alerts) != 0 {
			t.Fatalf("transient failure #%d should not alert yet, got %+v", i, al.alerts)
		}
	}
	if err := svc.ScanAllChains(ctx); err != nil {
		t.Fatal(err)
	}
	if len(al.alerts) != 1 || al.alerts[0].severity != "p1" {
		t.Fatalf("expected 1 p1 alert on 3rd consecutive failure, got %+v", al.alerts)
	}
	if err := svc.ScanAllChains(ctx); err != nil {
		t.Fatal(err)
	}
	if len(al.alerts) != 1 {
		t.Fatalf("expected cooldown to suppress 4th consecutive failure, got %+v", al.alerts)
	}

	// 2. Recovery resets streak; a subsequent single transient blip stays silent.
	prov.scanErr = nil
	if err := svc.ScanAllChains(ctx); err != nil {
		t.Fatal(err)
	}
	prov.scanErr = fmt.Errorf("two independent RPC responses required")
	if err := svc.ScanAllChains(ctx); err != nil {
		t.Fatal(err)
	}
	if len(al.alerts) != 1 {
		t.Fatalf("expected single post-recovery blip to stay silent, got %+v", al.alerts)
	}

	// 3. P0 RPC disagreement alerts immediately on the very first occurrence.
	prov.scanErr = nil
	if err := svc.ScanAllChains(ctx); err != nil {
		t.Fatal(err)
	}
	prov.scanErr = gateway.ErrRPCDisagreement
	if err := svc.ScanAllChains(ctx); err != nil {
		t.Fatal(err)
	}
	if len(al.alerts) != 2 || al.alerts[1].severity != "p0" {
		t.Fatalf("expected immediate p0 alert on RPC disagreement, got %+v", al.alerts)
	}
}
