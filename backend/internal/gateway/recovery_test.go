package gateway_test

import (
	"context"
	"fmt"
	"math/big"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/payhex/payhex/backend/internal/adapter/evm"
	"github.com/payhex/payhex/backend/internal/gateway"
	"github.com/payhex/payhex/backend/internal/kit"
	"github.com/payhex/payhex/backend/internal/store"
)

type recoveryRPC struct {
	*reviewProvider
	only          string
	balByAddr     map[string]string
	failBalanceAt int
	lookups       int
	receiptErr    error
	scanned       []gateway.OnChainTransfer
	scanErr       error
	lastCursor    uint64
	scanHook      func(ctx context.Context, spec gateway.EVMChainSpec, cursor uint64, hash string, loadAddresses func() ([]string, error)) (gateway.ScanResult, error)
}

func (r *recoveryRPC) Balance(ctx context.Context, code, token, address string) (string, error) {
	r.lookups++
	if r.failBalanceAt > 0 && r.lookups == r.failBalanceAt {
		return "0", context.DeadlineExceeded
	}
	if r.balByAddr != nil {
		if v, ok := r.balByAddr[strings.ToLower(address)]; ok {
			return v, nil
		}
		return "0", nil
	}
	if r.only != "" && !strings.EqualFold(address, r.only) {
		return "0", nil
	}
	return r.reviewProvider.Balance(ctx, code, token, address)
}

func (r *recoveryRPC) Receipt(ctx context.Context, s gateway.EVMChainSpec, h string) (gateway.TxReceiptStatus, error) {
	if r.receiptErr != nil {
		return gateway.TxReceiptStatus{}, r.receiptErr
	}
	return r.reviewProvider.Receipt(ctx, s, h)
}

func (r *recoveryRPC) Scan(ctx context.Context, spec gateway.EVMChainSpec, cursor uint64, hash string, loadAddresses func() ([]string, error)) (gateway.ScanResult, error) {
	r.lastCursor = cursor
	if r.scanHook != nil {
		return r.scanHook(ctx, spec, cursor, hash, loadAddresses)
	}
	if loadAddresses != nil {
		if _, err := loadAddresses(); err != nil {
			return gateway.ScanResult{FromBlock: cursor + 1}, err
		}
	}
	return gateway.ScanResult{FromBlock: cursor + 1, Block: cursor + 2, Hash: hash, Transfers: r.scanned}, r.scanErr
}

func setupRecovery(t *testing.T) (*reviewCase, *recoveryRPC) {
	t.Helper()
	c := setupReview(t, twoProviders)
	rpc := &recoveryRPC{reviewProvider: c.rpc}
	cfg := kit.Config{ExecutorAddress: testVault, RPCBSC: twoProviders, Manifest: &kit.DeploymentManifest{Chains: map[string]kit.ChainDeployment{"bsc": {ChainID: 56, VaultRegistry: testVault, ReceiverDeployer: testDeployer, ReceiverImplementation: testVault, DefaultVault: testVault}}}}
	c.Service = gateway.NewService(c.db, cfg, rpc, c.kyt, &mockDeliverer{}, nil)
	return c, rpc
}

func requireSuccess(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func countRows(t *testing.T, c *reviewCase, q string) int {
	t.Helper()
	var n int
	requireSuccess(t, c.db.Reader.QueryRow(q).Scan(&n))
	return n
}

func startBatch(t *testing.T, c *reviewCase) (store.Transfer, string) {
	t.Helper()
	ctx := t.Context()
	tx := c.ingest(t, c.dep.Address, 80, 100)
	c.rpc.balRaw = tx.RawAmount
	c.rpc.signedHash = reviewHash(t)
	requireSuccess(t, c.RunAutoSweepTick(ctx))
	row, err := c.db.Read(ctx).GetTransferByID(ctx, tx.ID)
	requireSuccess(t, err)
	if row.SweepBatchID == nil {
		t.Fatal("missing batch")
	}
	return row, *row.SweepBatchID
}

func TestSweepPreviewDoesNotHaltScanner(t *testing.T) {
	c, r := setupRecovery(t)
	_, id := startBatch(t, c)
	r.receiptErr = gateway.ErrRPCDisagreement
	_, err := c.SweepEvidence(t.Context(), id)
	ch, e := c.db.Read(t.Context()).GetEVMChain(t.Context(), "bsc")
	requireSuccess(t, e)

	if err == nil || ch.LastScanError != "" {
		t.Fatal("unexpected ledger result")
	}
}

func TestReplacementRequiresIntactBalances(t *testing.T) {
	c, _ := setupRecovery(t)
	tx, id := startBatch(t, c)
	ctx := t.Context()
	c.rpc.receipt = c.receipt(t, tx)
	r := &c.rpc.receipt
	r.SweptEvents = nil
	r.Input = "0x"
	r.LogsHash = reviewHash(t)
	r.To = testDeployer
	in := gateway.ResolveSweepBatchInput{ReplacementTxHash: reviewHash(t), Note: "manual cancellation"}
	r.LogCount = 1
	if _, err := c.ResolveSweepBatch(ctx, "test", "", id, in); err == nil {
		t.Fatal("ignored foreign logs")
	}
	r.LogCount = 0
	c.rpc.balRaw = "0"
	if _, err := c.ResolveSweepBatch(ctx, "test", "", id, in); err == nil {
		t.Fatal("ignored balance mismatch")
	}
	c.rpc.balRaw = tx.RawAmount
	if _, err := c.RecheckSweepBatch(ctx, "test", "", id); err == nil {
		t.Fatal("released original transaction without events")
	}
	batch, err := c.ResolveSweepBatch(ctx, "test", "", id, in)
	requireSuccess(t, err)
	if batch.Status != "voided" || batch.VoidReason != "superseded" || batch.OriginalTxHash != c.rpc.signedHash || batch.TxHash != in.ReplacementTxHash || batch.BlockHash != r.BlockHash {
		t.Fatalf("bad replacement record: %+v", batch)
	}
	if countRows(t, c, "SELECT count(*) FROM transfers WHERE sweep_batch_id IS NULL AND swept_at IS NULL") != 1 {
		t.Fatal("reservation not released")
	}
}

func TestSweepBeyondBlockedReceivers(t *testing.T) {
	c, r := setupRecovery(t)
	ctx := t.Context()
	for i := 0; i < 129; i++ {
		dep, err := c.GetOrCreateDepositAccount(ctx, c.app, fmt.Sprintf("u%d", i), nil)
		requireSuccess(t, err)
		tx := c.ingest(t, dep.Address, 80, 100)
		c.rpc.balRaw = tx.RawAmount
	}
	requireSuccess(t, c.db.Reader.QueryRow("SELECT receiver_address FROM v_sweepable_clean_transfers ORDER BY receiver_id DESC LIMIT 1").Scan(&r.only))
	plan, err := c.ExportOfflineBatch(ctx, c.app.ID, "bsc", "USDT", "")
	requireSuccess(t, err)
	if plan.ReceiverCount != 1 || len(plan.Skipped) != 128 || r.lookups != 129 {
		t.Fatalf("checked %d skipped %d", r.lookups, len(plan.Skipped))
	}
	c.rpc.signedHash = reviewHash(t)
	requireSuccess(t, c.RunAutoSweepTick(ctx))
	if r.lookups != 258 || c.rpc.broadcasts != 1 {
		t.Fatal("automated selection stalled")
	}
}

func TestClosedOrderFulfillment(t *testing.T) {
	for _, mode := range []string{"cancelled", "expired_after_kyt_error"} {
		t.Run(mode, func(t *testing.T) {
			c, _ := setupRecovery(t)
			ctx := t.Context()
			o, err := c.CreatePaymentOrder(ctx, c.app, gateway.CreateOrderInput{AmountUSD: "10", ExternalOrderID: "review"})
			requireSuccess(t, err)
			var tx store.Transfer
			if mode == "cancelled" {
				_, err = c.CancelPaymentOrder(ctx, c.app, o.ID)
				requireSuccess(t, err)
				tx = c.ingest(t, o.Address, 4, 100)
			} else {
				c.kyt.res = gateway.KYTResult{Status: gateway.KYTStatusError, Detail: "{}"}
				tx = c.ingest(t, o.Address, 4, 100)
				_, err = c.db.Writer.Exec("UPDATE payment_orders SET expires_at='2020-01-01T00:00:00Z' WHERE id=?", o.ID)
				requireSuccess(t, err)
				requireSuccess(t, c.ExpireStaleOrders(ctx))
				c.kyt.res = gateway.KYTResult{}
				_, err = c.RecheckTransferKYT(ctx, "operator", "", tx.ID, "verified")
				requireSuccess(t, err)
			}
			_, err = c.ApproveTransfer(ctx, "operator", "", tx.ID, "accept")
			if err == nil {
				t.Fatal("generic approval accepted closed payment")
			}
			ids := []string{tx.ID}
			resolve := func() error {
				return c.ResolveClosedOrder(ctx, "operator", "", o.ID, "fulfill", "accept late payment", ids)
			}
			if resolve() == nil {
				t.Fatal("accepted short payment")
			}
			other := c.ingest(t, o.Address, 6, 101)
			ids = append(ids, other.ID)
			requireSuccess(t, resolve())
			if resolve() == nil {
				t.Fatal("duplicate resolution")
			}
			row, err := c.GetPaymentOrder(ctx, c.app, o.ID)
			requireSuccess(t, err)
			paid := countRows(t, c, "SELECT count(*) FROM webhook_deliveries WHERE event_type='order.paid'")

			if row.Status != "paid" || row.PaidMicroUSD != 10000000 || paid != 1 {
				t.Fatal("unexpected ledger result")
			}
		})
	}
}

func TestTreasuryOnlyManualRecovery(t *testing.T) {
	c, _ := setupRecovery(t)
	ctx := t.Context()
	order, err := c.CreatePaymentOrder(ctx, c.app, gateway.CreateOrderInput{AmountUSD: "80", ExternalOrderID: "late"})
	requireSuccess(t, err)
	_, err = c.CancelPaymentOrder(ctx, c.app, order.ID)
	requireSuccess(t, err)
	tx := c.ingest(t, order.Address, 80, 100)
	c.rpc.balRaw = tx.RawAmount
	requireSuccess(t, c.ResolveClosedOrder(ctx, "admin", "", order.ID, "recover", "do not fulfill", []string{tx.ID}))
	requireSuccess(t, c.RunAutoSweepTick(ctx))
	if c.rpc.broadcasts != 0 {
		t.Fatal("automatic recovery")
	}
	plan, err := c.ExportOfflineBatch(ctx, c.app.ID, "bsc", "USDT", "")
	requireSuccess(t, err)
	if !plan.IncludesRecovery || plan.TotalMicroUSD != tx.AmountMicroUsd {
		t.Fatal("missing recovery disclosure")
	}
	c.rpc.receipt = c.receipt(t, tx)
	c.rpc.receipt.SweptEvents[0].Receiver = order.Address
	_, err = c.ConfirmOfflineSweep(ctx, "admin", "", "bsc", reviewHash(t))
	requireSuccess(t, err)
	o, err := c.GetPaymentOrder(ctx, c.app, order.ID)
	requireSuccess(t, err)
	if o.Status != "closed" || o.PaidMicroUSD != 0 || countRows(t, c, "SELECT count(*) FROM webhook_deliveries WHERE event_type='order.paid'") != 0 {
		t.Fatal("recovery credited order")
	}
	rep, err := c.db.VerifyInvariants(ctx)
	requireSuccess(t, err)
	if !rep.Healthy() {
		t.Fatalf("invalid ledger %+v", rep)
	}
}

func TestDisabledChainManualExit(t *testing.T) {
	c, _ := setupRecovery(t)
	ctx := t.Context()
	tx := c.ingest(t, c.dep.Address, 80, 100)
	c.rpc.balRaw = tx.RawAmount
	_, err := c.ExportOfflineBatch(ctx, c.app.ID, "bsc", "USDT", "")
	requireSuccess(t, err)
	requireSuccess(t, c.SetChainEnabled(ctx, "test", "", "bsc", false))
	_, off := c.ExportOfflineBatch(ctx, c.app.ID, "bsc", "USDT", "")
	auto := c.RunAutoSweepTick(ctx)

	if off != nil || auto != nil || c.rpc.broadcasts != 0 {
		t.Fatal("unexpected ledger result")
	}
}

type screeningCounter struct{ calls int }

func (k *screeningCounter) CheckKYT(ctx context.Context, req gateway.KYTRequest) (gateway.KYTResult, error) {
	k.calls++
	return gateway.KYTResult{Status: gateway.KYTStatusClean, Summary: "clean", Detail: "{}"}, nil
}

func TestScanReusesSuccessfulScreenings(t *testing.T) {
	c, r := setupRecovery(t)
	ctx := t.Context()
	k := new(screeningCounter)
	cfg := kit.Config{RPCBSC: twoProviders, Manifest: &kit.DeploymentManifest{Chains: map[string]kit.ChainDeployment{"bsc": {ChainID: 56, VaultRegistry: testVault, ReceiverDeployer: testDeployer, ReceiverImplementation: testVault, DefaultVault: testVault}}}}
	c.Service = gateway.NewService(c.db, cfg, r, k, &mockDeliverer{}, nil)
	tx := candidateTransfer(t, c.dep.Address, 1, 201)
	tx.RawAmount = "1"
	tx.AmountMicroUSD = 0
	for i := 0; i < 30; i++ {
		tx.LogIndex = uint64(i)
		r.scanned = append(r.scanned, tx)
	}
	requireSuccess(t, c.ScanAllChains(ctx))
	n := countRows(t, c, "SELECT count(*) FROM transfers WHERE status='manual_review'")

	if k.calls != 1 || n != 0 || countRows(t, c, "SELECT count(*) FROM transfers WHERE status='below_minimum'") != 30 {
		t.Fatal("unexpected ledger result")
	}
}

func TestScannedPendingRange(t *testing.T) {
	c, r := setupRecovery(t)
	ctx := t.Context()
	tx := candidateTransfer(t, c.dep.Address, 10, 201)
	tx.Confirmations = 1
	c.rpc.candidate = tx
	_, err := c.CheckTx(ctx, c.app.ID, "bsc", tx.TxHash)
	requireSuccess(t, err)
	earlier := candidateTransfer(t, c.dep.Address, 2, 80)
	earlier.Confirmations = 1
	c.rpc.candidate = earlier
	_, err = c.CheckTx(ctx, c.app.ID, "bsc", earlier.TxHash)
	requireSuccess(t, err)
	tx.Confirmations = 45
	tx.LogIndex++
	tx.BlockHash = reviewHash(t)
	r.scanned = []gateway.OnChainTransfer{tx}
	requireSuccess(t, c.ScanAllChains(ctx))
	ch, err := c.db.Read(ctx).GetEVMChain(ctx, "bsc")
	requireSuccess(t, err)
	old := countRows(t, c, "SELECT count(*) FROM pending_transfers")
	eligible := countRows(t, c, "SELECT count(*) FROM v_sweepable_clean_transfers")

	if ch.LastScannedBlock != 202 || old != 1 || eligible != 0 || countRows(t, c, "SELECT count(*) FROM pending_transfers WHERE block_number=80") != 1 {
		t.Fatal("unexpected ledger result")
	}
}

func TestHistoricalSweepBeforeQuarantine(t *testing.T) {
	for _, chain := range []string{"bsc", "arbitrum"} {
		t.Run(chain, func(t *testing.T) {
			c, _ := setupRecovery(t)
			ctx := t.Context()
			clean := c.ingest(t, c.dep.Address, 10, 100)
			tx := candidateTransfer(t, c.dep.Address, 1, 102)
			if chain == "arbitrum" {
				tx.Chain = chain
				tx.Confirmations = 150
				tx.TokenContract = evm.ArbitrumUSDTContractHex
				tx.RawAmount = "1000000"
			}
			c.kyt.res = gateway.KYTResult{Status: gateway.KYTStatusFlagged, Detail: "{}"}
			flagged, err := c.IngestConfirmedTransfer(ctx, tx)
			requireSuccess(t, err)
			if flagged.Status != "manual_review" {
				t.Fatal(flagged.Status)
			}
			if countRows(t, c, "SELECT count(*) FROM receiver_addresses WHERE quarantined_at IS NOT NULL") != 1 {
				t.Fatal("expected quarantine")
			}

			c.rpc.receipt = c.receipt(t, clean)
			_, err = c.ConfirmOfflineSweep(ctx, "test", "", "bsc", reviewHash(t))
			if chain != "bsc" {
				if err == nil {
					t.Fatal("cross-chain quarantine requires review")
				}
				return
			}
			requireSuccess(t, err)
			report, err := c.db.VerifyInvariants(ctx)
			requireSuccess(t, err)

			if report.QuarantinedSweepViolations != 0 {
				t.Fatal("unexpected ledger result")
			}
		})
	}
}

func TestSubMicroDoesNotNotify(t *testing.T) {
	c, _ := setupRecovery(t)
	ctx := t.Context()
	o, err := c.CreatePaymentOrder(ctx, c.app, gateway.CreateOrderInput{ExternalOrderID: "dust", AmountUSD: "10"})
	requireSuccess(t, err)
	tx := candidateTransfer(t, o.Address, 1, 101)
	tx.RawAmount = "1"
	tx.AmountMicroUSD = 0
	row, err := c.IngestConfirmedTransfer(ctx, tx)
	requireSuccess(t, err)
	n := countRows(t, c, "SELECT count(*) FROM webhook_deliveries WHERE event_type='order.partial'")

	if n != 0 || row.Status != "below_minimum" {
		t.Fatal("unexpected ledger result")
	}
}

func TestReplacementRequiresMissingAddress(t *testing.T) {
	for _, auto := range []bool{false, true} {
		c, _ := setupRecovery(t)
		ctx := t.Context()
		_, err := c.db.Writer.Exec("UPDATE applications SET auto_rotate_on_quarantine=? WHERE id=?", auto, c.app.ID)
		requireSuccess(t, err)
		c.kyt.res = gateway.KYTResult{Status: gateway.KYTStatusFlagged, Detail: "{}"}
		tx := c.ingest(t, c.dep.Address, 2, 100)
		before, err := c.GetDepositAccount(ctx, c.app.ID, c.dep.ID)
		requireSuccess(t, err)
		_, next, err := c.AdminRotateReceiver(ctx, "operator", "", tx.ReceiverID, "replace")
		if (before.Address != "") != auto || (err != nil) != auto || (!auto && next == "") {
			t.Fatalf("replacement policy failed auto=%t err=%v", auto, err)
		}
	}
}

func TestWebhookKeyVerification(t *testing.T) {
	c := setupReview(t, twoProviders)
	ctx := t.Context()
	requireSuccess(t, c.VerifyWebhookKeys(ctx))
	wrong := gateway.NewService(c.db, kit.Config{MasterKeyBytes: make([]byte, 32)}, nil, nil, nil, nil)
	if err := wrong.VerifyWebhookKeys(ctx); err == nil {
		t.Fatal("incorrect master key accepted")
	}
	_, err := c.db.Writer.Exec("UPDATE applications SET prev_webhook_secret_enc='invalid' WHERE id=?", c.app.ID)
	requireSuccess(t, err)
	if err := c.VerifyWebhookKeys(ctx); err == nil {
		t.Fatal("invalid previous secret accepted")
	}
}

func TestQuarantinePositionInSweepBlock(t *testing.T) {
	for _, index := range []uint64{2, 4} {
		c, _ := setupRecovery(t)
		ctx := t.Context()
		clean := c.ingest(t, c.dep.Address, 10, 100)
		c.rpc.receipt = c.receipt(t, clean)
		tx := candidateTransfer(t, c.dep.Address, 1, 101)
		tx.BlockHash = c.rpc.receipt.BlockHash
		tx.LogIndex = index
		c.kyt.res = gateway.KYTResult{Status: gateway.KYTStatusFlagged, Detail: "{}"}
		_, err := c.IngestConfirmedTransfer(ctx, tx)
		requireSuccess(t, err)
		_, err = c.ConfirmOfflineSweep(ctx, "admin", "", "bsc", reviewHash(t))
		if (err == nil) != (index > 3) {
			t.Fatalf("risk index %d, sweep index 3: %v", index, err)
		}
		report, err := c.db.VerifyInvariants(ctx)
		requireSuccess(t, err)
		if !report.Healthy() {
			t.Fatalf("unexpected violations %+v", report)
		}
	}
}

func TestScanAnchorIsNotEvidence(t *testing.T) {
	c, r := setupRecovery(t)
	ctx := t.Context()
	tx := c.ingest(t, c.dep.Address, 10, 100)
	c.rpc.receipt = c.receipt(t, tx)
	requireSuccess(t, c.ResetChainCursor(ctx, "cli", "", "bsc", 101, "verified incident"))
	if _, err := c.ConfirmOfflineSweep(ctx, "admin", "", "bsc", reviewHash(t)); err == nil {
		t.Fatal("unscanned anchor accepted")
	}
	r.scanned = []gateway.OnChainTransfer{candidateTransfer(t, c.dep.Address, 1, 102)}
	requireSuccess(t, c.ScanAllChains(ctx))
	ch, err := c.db.Read(ctx).GetEVMChain(ctx, "bsc")
	requireSuccess(t, err)
	if ch.ScanStartBlock != 101 || ch.LastScannedBlock != 103 || ch.LastScanError != "" {
		t.Fatalf("failed resume: %+v", ch)
	}
}

func TestFirstScanFailurePinsStartWithoutAdvancing(t *testing.T) {
	c, r := setupRecovery(t)
	ctx := t.Context()
	requireSuccess(t, c.ResetChainCursor(ctx, "cli", "", "bsc", 0, "rescan"))
	r.scanErr = context.DeadlineExceeded
	requireSuccess(t, c.ScanAllChains(ctx))
	ch, err := c.db.Read(ctx).GetEVMChain(ctx, "bsc")
	requireSuccess(t, err)
	if ch.LastScannedBlock != 0 || ch.ScanStartBlock != 1 || ch.LastScanOkAt != nil || ch.LastScanError == "" {
		t.Fatalf("invalid partial progress: %+v", ch)
	}
	r.scanErr = nil
	requireSuccess(t, c.ScanAllChains(ctx))
	if r.lastCursor != 1 {
		t.Fatalf("lost anchor on retry: %d", r.lastCursor)
	}
}

func TestAutomaticSweepContinuesAfterSelectionBudget(t *testing.T) {
	c, r := setupRecovery(t)
	ctx := t.Context()
	for i := range 161 {
		dep, err := c.GetOrCreateDepositAccount(ctx, c.app, fmt.Sprintf("buyer%d", i), nil)
		requireSuccess(t, err)
		tx := c.ingest(t, dep.Address, 80, 100)
		r.balRaw = tx.RawAmount
	}
	requireSuccess(t, c.db.Reader.QueryRow("SELECT receiver_address FROM v_sweepable_clean_transfers ORDER BY receiver_id DESC LIMIT 1").Scan(&r.only))
	r.signedHash = reviewHash(t)
	if err := c.RunAutoSweepTick(ctx); err == nil || r.lookups != 160 || r.broadcasts != 0 {
		t.Fatalf("selection limit: %v, %d", err, r.lookups)
	}
	requireSuccess(t, c.RunAutoSweepTick(ctx))
	if r.lookups != 161 || r.broadcasts != 1 {
		t.Fatalf("selection did not resume: calls=%d broadcasts=%d", r.lookups, r.broadcasts)
	}
}

func TestScanNewAddressCreatedMidMultiChainLoopCreditsBoundaryBlocks(t *testing.T) {
	c, r := setupRecovery(t)
	ctx := t.Context()
	cfg := kit.Config{
		ExecutorAddress: testVault,
		RPCBSC:          twoProviders,
		RPCArbitrum:     twoProviders,
		Manifest: &kit.DeploymentManifest{
			Chains: map[string]kit.ChainDeployment{
				"bsc":      {ChainID: 56, VaultRegistry: testVault, ReceiverDeployer: testDeployer, ReceiverImplementation: testVault, DefaultVault: testVault},
				"arbitrum": {ChainID: 42161, VaultRegistry: testVault, ReceiverDeployer: testDeployer, ReceiverImplementation: testVault, DefaultVault: testVault},
			},
		},
	}
	c.Service = gateway.NewService(c.db, cfg, r, c.kyt, &mockDeliverer{}, nil)

	// Arbitrum starts at 700; round 1 scans [700..1500] and round 2 scans [1380..1510] (120-block overlap).
	// A new receiver created during BSC scan receives Arbitrum payments at blocks 1379 and 1380.
	// Block 1379 falls strictly before round 2's overlap start (1380), so it must be captured in round 1.
	now := kit.NowUTC()
	_, err := c.db.Writer.Exec(
		`UPDATE evm_chains SET scan_start_block = 700, last_scanned_block = 700, last_scanned_hash = ?, last_scan_ok_at = ?, last_scan_error = '' WHERE code = 'arbitrum'`,
		reviewHash(t), now,
	)
	requireSuccess(t, err)

	var newAddr string
	var arbTxs []gateway.OnChainTransfer
	round := 0
	r.scanHook = func(ctx context.Context, spec gateway.EVMChainSpec, cursor uint64, hash string, loadAddresses func() ([]string, error)) (gateway.ScanResult, error) {
		if spec.Code == "bsc" {
			if round == 0 {
				// Simulate a new deposit account created while BSC is being scanned.
				dep, err := c.GetOrCreateDepositAccount(ctx, c.app, "mid-loop-user", nil)
				requireSuccess(t, err)
				newAddr = dep.Address
				for _, blk := range []uint64{1379, 1380} {
					arbTxs = append(arbTxs, gateway.OnChainTransfer{
						Chain:          "arbitrum",
						TxHash:         reviewHash(t),
						LogIndex:       0,
						BlockNumber:    blk,
						BlockHash:      reviewHash(t),
						Confirmations:  150,
						TokenSymbol:    "USDT",
						TokenContract:  evm.ArbitrumUSDTContractHex,
						FromAddress:    "0x70997970c51812dc3a010c7d01b50e0d17dc79c8",
						ToAddress:      newAddr,
						RawAmount:      "10000000",
						AmountMicroUSD: 10_000_000,
					})
				}
			}
			_, err := loadAddresses()
			return gateway.ScanResult{FromBlock: cursor + 1, Block: cursor + 2, Hash: reviewHash(t)}, err
		}
		// Arbitrum: fix window first, then load watched addresses.
		var from, end uint64
		if round == 0 {
			from, end = 700, 1500
		} else {
			from, end = 1380, 1510
		}
		addrs, err := loadAddresses()
		if err != nil {
			return gateway.ScanResult{FromBlock: from}, err
		}
		watched := make(map[string]bool, len(addrs))
		for _, a := range addrs {
			watched[strings.ToLower(a)] = true
		}
		var matched []gateway.OnChainTransfer
		for _, tx := range arbTxs {
			if tx.BlockNumber >= from && tx.BlockNumber <= end && watched[strings.ToLower(tx.ToAddress)] {
				matched = append(matched, tx)
			}
		}
		return gateway.ScanResult{FromBlock: from, Block: end, Hash: reviewHash(t), Transfers: matched}, nil
	}

	requireSuccess(t, c.ScanAllChains(ctx))
	round = 1
	requireSuccess(t, c.ScanAllChains(ctx))

	var credited1379, credited1380 int
	requireSuccess(t, c.db.Reader.QueryRow(`SELECT COUNT(*) FROM transfers WHERE chain_code='arbitrum' AND to_address=? AND block_number=1379 AND status='credited'`, strings.ToLower(newAddr)).Scan(&credited1379))
	requireSuccess(t, c.db.Reader.QueryRow(`SELECT COUNT(*) FROM transfers WHERE chain_code='arbitrum' AND to_address=? AND block_number=1380 AND status='credited'`, strings.ToLower(newAddr)).Scan(&credited1380))
	if credited1379 != 1 || credited1380 != 1 {
		t.Fatalf("expected both blocks 1379 and 1380 credited, got 1379=%d 1380=%d", credited1379, credited1380)
	}
}

func TestScanCursorResetRacePreventsStaleOverwrite(t *testing.T) {
	t.Run("stale scan success rejected after reset 150 to 50", func(t *testing.T) {
		c, r := setupRecovery(t)
		ctx := t.Context()
		requireSuccess(t, c.ResetChainCursor(ctx, "cli", "", "bsc", 150, "initial start"))
		// Seed a pending transfer in [150..200] that must NOT be cleared if the stale scan fails CAS.
		rcv, err := c.db.Read(ctx).GetReceiverAddressByHex(ctx, strings.ToLower(c.dep.Address))
		requireSuccess(t, err)
		now := kit.NowUTC()
		_, err = c.db.Write(ctx).UpsertPendingTransfer(ctx, store.UpsertPendingTransferParams{
			ID: "pnd_race_1", ChainCode: "bsc", TxHash: reviewHash(t), LogIndex: 0,
			ReceiverID: rcv.ID, OwnerKind: gateway.OwnerDepositAccount, OwnerID: c.dep.ID,
			TokenSymbol: "USDT", TokenContract: evm.BSCUSDTContractHex,
			FromAddress: "0x70997970c51812dc3a010c7d01b50e0d17dc79c8", ToAddress: c.dep.Address,
			BlockNumber: 175, Confirmations: 1, MinConfirmations: 15,
			RawAmount: "1000000000000000000", AmountMicroUsd: 1_000_000, DetectedAt: now, UpdatedAt: now,
		})
		requireSuccess(t, err)

		r.scanHook = func(ctx context.Context, spec gateway.EVMChainSpec, cursor uint64, hash string, loadAddresses func() ([]string, error)) (gateway.ScanResult, error) {
			if _, err := loadAddresses(); err != nil {
				return gateway.ScanResult{}, err
			}
			// Operator resets scan_start_block 150 -> 50 while scan [150..200] is in flight.
			requireSuccess(t, c.ResetChainCursor(ctx, "cli", "", "bsc", 50, "rewind to 50"))
			return gateway.ScanResult{FromBlock: 150, Block: 200, Hash: reviewHash(t)}, nil
		}

		requireSuccess(t, c.ScanAllChains(ctx))
		ch, err := c.db.Read(ctx).GetEVMChain(ctx, "bsc")
		requireSuccess(t, err)
		if ch.ScanStartBlock != 50 || ch.LastScannedBlock != 0 || ch.LastScannedHash != "" || ch.LastScanError != "" {
			t.Fatalf("stale scan clobbered reset cursor: %+v", ch)
		}
		if countRows(t, c, "SELECT COUNT(*) FROM pending_transfers WHERE id='pnd_race_1'") != 1 {
			t.Fatal("stale scan cleared pending transfer despite CAS rejection")
		}
	})

	t.Run("stale scan error does not taint reset cursor", func(t *testing.T) {
		c, r := setupRecovery(t)
		ctx := t.Context()
		requireSuccess(t, c.ResetChainCursor(ctx, "cli", "", "bsc", 150, "initial start"))
		r.scanHook = func(ctx context.Context, spec gateway.EVMChainSpec, cursor uint64, hash string, loadAddresses func() ([]string, error)) (gateway.ScanResult, error) {
			requireSuccess(t, c.ResetChainCursor(ctx, "cli", "", "bsc", 50, "rewind to 50"))
			return gateway.ScanResult{FromBlock: 150}, context.DeadlineExceeded
		}
		requireSuccess(t, c.ScanAllChains(ctx))
		ch, err := c.db.Read(ctx).GetEVMChain(ctx, "bsc")
		requireSuccess(t, err)
		if ch.ScanStartBlock != 50 || ch.LastScannedBlock != 0 || ch.LastScanError != "" {
			t.Fatalf("stale scan error tainted reset cursor: %+v", ch)
		}
	})
}

func TestSupersededCancellationWithPostReservationEvents(t *testing.T) {
	for _, scenario := range []string{"post_clean_deposit", "post_one_wei_dust", "post_quarantine"} {
		t.Run(scenario, func(t *testing.T) {
			c, _ := setupRecovery(t)
			ctx := t.Context()
			tx1, batchID := startBatch(t, c)
			expectedRaw, _ := new(big.Int).SetString(tx1.RawAmount, 10)

			switch scenario {
			case "post_clean_deposit":
				tx2 := c.ingest(t, c.dep.Address, 10, 102)
				add, _ := new(big.Int).SetString(tx2.RawAmount, 10)
				expectedRaw.Add(expectedRaw, add)
			case "post_one_wei_dust":
				dust := candidateTransfer(t, c.dep.Address, 1, 102)
				dust.RawAmount = "1"
				dust.AmountMicroUSD = 0
				_, err := c.IngestConfirmedTransfer(ctx, dust)
				requireSuccess(t, err)
				expectedRaw.Add(expectedRaw, big.NewInt(1))
			case "post_quarantine":
				c.kyt.res = gateway.KYTResult{Status: gateway.KYTStatusFlagged, Summary: "sanctioned", Detail: "{}"}
				txFlagged := c.ingest(t, c.dep.Address, 5, 102)
				add, _ := new(big.Int).SetString(txFlagged.RawAmount, 10)
				expectedRaw.Add(expectedRaw, add)
			}

			c.rpc.receipt = c.receipt(t, tx1)
			c.rpc.receipt.SweptEvents = nil
			c.rpc.receipt.Input = "0x"
			c.rpc.receipt.LogCount = 0
			c.rpc.receipt.LogsHash = reviewHash(t)
			c.rpc.receipt.To = testVault

			in := gateway.ResolveSweepBatchInput{ReplacementTxHash: reviewHash(t), Note: "confirmed cancel tx"}

			// Old balance (missing post-reservation funds) MUST be rejected!
			c.rpc.balRaw = tx1.RawAmount
			if _, err := c.ResolveSweepBatch(ctx, "admin", "", batchID, in); err == nil {
				t.Fatal("accepted cancellation when post-reservation funds were missing on-chain")
			}

			// Exact full unswept raw balance MUST succeed and release reservation!
			c.rpc.balRaw = expectedRaw.String()
			batch, err := c.ResolveSweepBatch(ctx, "admin", "", batchID, in)
			requireSuccess(t, err)
			if batch.Status != gateway.SweepStatusVoided || batch.VoidReason != "superseded" || batch.OriginalTxHash != c.rpc.signedHash {
				t.Fatalf("unexpected voided batch: %+v", batch)
			}
			if countRows(t, c, "SELECT COUNT(*) FROM transfers WHERE sweep_batch_id IS NOT NULL") != 0 {
				t.Fatal("reservation not released after superseded cancellation")
			}

			if scenario == "post_quarantine" {
				// Quarantine MUST remain permanent and receiver MUST NOT re-enter clean sweep pool.
				if countRows(t, c, "SELECT COUNT(*) FROM receiver_addresses WHERE quarantined_at IS NOT NULL") != 1 {
					t.Fatal("quarantine was cleared by sweep cancellation")
				}
				if countRows(t, c, "SELECT COUNT(*) FROM v_sweepable_clean_transfers") != 0 {
					t.Fatal("quarantined receiver became sweepable after cancellation")
				}
			} else {
				// Non-quarantined receiver should be cleanly sweepable again.
				if countRows(t, c, "SELECT COUNT(*) FROM v_sweepable_clean_transfers") != 2 {
					t.Fatal("clean transfers not sweepable after cancellation")
				}
			}
			rep, err := c.db.VerifyInvariants(ctx)
			requireSuccess(t, err)
			if !rep.Healthy() {
				t.Fatalf("invariants violated: %+v", rep)
			}
		})
	}
}

func TestHistoricalSweepManualQuarantineCrossSecondAndRestart(t *testing.T) {
	c, _ := setupRecovery(t)
	ctx := t.Context()
	clean := c.ingest(t, c.dep.Address, 10, 100)
	// Retire address so the second clean transfer lands in manual_review, then manually reject with quarantine=true.
	_, err := c.RotateDepositAddress(ctx, c.app, c.dep.ID, "rotate")
	requireSuccess(t, err)
	late := c.ingest(t, c.dep.Address, 2, 102)
	_, err = c.RejectTransfer(ctx, "admin", "", late.ID, "manual quarantine", true)
	requireSuccess(t, err)

	// Sleep >1s so swept_at strictly exceeds quarantined_at, proving invariants use block/log order, not wall clock.
	time.Sleep(1100 * time.Millisecond)

	// Same-chain sweep at block 101 (precedes manual quarantine transfer at block 102) MUST reconcile cleanly.
	c.rpc.receipt = c.receipt(t, clean)
	c.rpc.receipt.BlockNumber = 101
	_, err = c.ConfirmOfflineSweep(ctx, "admin", "", "bsc", reviewHash(t))
	requireSuccess(t, err)

	// Negative check: same-chain manual quarantine at block 101 log 2 BEFORE sweep log 3 MUST fail.
	c2, _ := setupRecovery(t)
	clean2 := c2.ingest(t, c2.dep.Address, 10, 100)
	_, err = c2.RotateDepositAddress(ctx, c2.app, c2.dep.ID, "rotate")
	requireSuccess(t, err)
	blockHash := reviewHash(t)
	late2 := candidateTransfer(t, c2.dep.Address, 2, 101)
	late2.BlockHash = blockHash
	late2.LogIndex = 2
	late2Row, err := c2.IngestConfirmedTransfer(ctx, late2)
	requireSuccess(t, err)
	_, err = c2.RejectTransfer(ctx, "admin", "", late2Row.ID, "manual quarantine", true)
	requireSuccess(t, err)
	c2.rpc.receipt = c2.receipt(t, clean2)
	c2.rpc.receipt.BlockNumber = 101
	c2.rpc.receipt.BlockHash = blockHash
	if _, err := c2.ConfirmOfflineSweep(ctx, "admin", "", "bsc", reviewHash(t)); err == nil {
		t.Fatal("accepted sweep that occurred after same-chain manual quarantine in same block")
	}

	// Reopen persisted DB from disk (restart simulation) and verify invariants remain 100% healthy.
	dir := t.TempDir()
	_, err = c.db.Writer.Exec("VACUUM INTO ?", filepath.Join(dir, "payhex.db"))
	requireSuccess(t, err)
	reopened, err := store.OpenExisting(dir, store.OpenOptions{ReadOnly: true})
	requireSuccess(t, err)
	t.Cleanup(func() { _ = reopened.Close() })
	rep, err := reopened.VerifyInvariants(ctx)
	requireSuccess(t, err)
	if !rep.Healthy() {
		t.Fatalf("invariants violated after cross-second restart: %+v", rep)
	}
}

func TestHistoricalSweepCrossChainQuarantineAuditedRecovery(t *testing.T) {
	c, _ := setupRecovery(t)
	ctx := t.Context()
	clean := c.ingest(t, c.dep.Address, 10, 100)

	// Flagged transfer on Arbitrum quarantines the same counterfactual receiver.
	arbRisk := candidateTransfer(t, c.dep.Address, 1, 500)
	arbRisk.Chain = "arbitrum"
	arbRisk.Confirmations = 150
	arbRisk.TokenContract = evm.ArbitrumUSDTContractHex
	arbRisk.RawAmount = "1000000"
	c.kyt.res = gateway.KYTResult{Status: gateway.KYTStatusFlagged, Summary: "sanctioned", Detail: "{}"}
	_, err := c.IngestConfirmedTransfer(ctx, arbRisk)
	requireSuccess(t, err)

	time.Sleep(1100 * time.Millisecond)

	c.rpc.receipt = c.receipt(t, clean)
	sweepTx := reviewHash(t)

	// 1. Default offline confirmation MUST fail closed.
	if _, err := c.ConfirmOfflineSweep(ctx, "admin", "", "bsc", sweepTx); err == nil {
		t.Fatal("default confirm should reject cross-chain quarantine")
	}
	// 2. Ack without audit note MUST fail.
	if _, err := c.ConfirmOfflineSweepWithInput(ctx, "admin", "", gateway.ConfirmOfflineSweepInput{
		Chain: "bsc", TxHash: sweepTx, AckCrossChainQuarantine: true,
	}); err == nil {
		t.Fatal("cross-chain ack without note should fail")
	}
	// 3. Explicit audited historical reconciliation succeeds with full on-chain Swept proof.
	batch, err := c.ConfirmOfflineSweepWithInput(ctx, "admin", "", gateway.ConfirmOfflineSweepInput{
		Chain: "bsc", TxHash: sweepTx, AckCrossChainQuarantine: true,
		Note: "verified BSC sweep timestamp preceded Arbitrum quarantine",
	})
	requireSuccess(t, err)
	if batch.Status != gateway.SweepStatusConfirmed || batch.ItemCount != 1 {
		t.Fatalf("unexpected confirmed batch: %+v", batch)
	}
	// Quarantine must remain permanent, and audit action must be recorded.
	if countRows(t, c, "SELECT COUNT(*) FROM receiver_addresses WHERE quarantined_at IS NOT NULL") != 1 {
		t.Fatal("quarantine removed")
	}
	if countRows(t, c, "SELECT COUNT(*) FROM audit_logs WHERE action='sweeps.confirmed_quarantined_history'") != 1 {
		t.Fatal("missing audited historical quarantine reconciliation entry")
	}
	// Restart & verify invariants across >1s boundary.
	dir := t.TempDir()
	_, err = c.db.Writer.Exec("VACUUM INTO ?", filepath.Join(dir, "payhex.db"))
	requireSuccess(t, err)
	reopened, err := store.OpenExisting(dir, store.OpenOptions{ReadOnly: true})
	requireSuccess(t, err)
	t.Cleanup(func() { _ = reopened.Close() })
	rep, err := reopened.VerifyInvariants(ctx)
	requireSuccess(t, err)
	if !rep.Healthy() {
		t.Fatalf("invariants violated after cross-chain audited reconciliation: %+v", rep)
	}

	// 4. AckCrossChainQuarantine MUST NEVER override a same-chain post-quarantine sweep!
	cSame, _ := setupRecovery(t)
	cleanSame := cSame.ingest(t, cSame.dep.Address, 10, 99)
	cSame.kyt.res = gateway.KYTResult{Status: gateway.KYTStatusFlagged, Summary: "sanctioned", Detail: "{}"}
	_ = cSame.ingest(t, cSame.dep.Address, 1, 100)
	cSame.rpc.receipt = cSame.receipt(t, cleanSame)
	cSame.rpc.receipt.BlockNumber = 101 // AFTER same-chain risk at block 100!
	if _, err := cSame.ConfirmOfflineSweepWithInput(ctx, "admin", "", gateway.ConfirmOfflineSweepInput{
		Chain: "bsc", TxHash: reviewHash(t), AckCrossChainQuarantine: true, Note: "attempt override",
	}); err == nil {
		t.Fatal("AckCrossChainQuarantine must never override same-chain post-quarantine sweep")
	}
}

func TestAutoSweepPassesMinNonceFromRecordedBatches(t *testing.T) {
	c, r := setupRecovery(t)
	ctx := t.Context()
	// Batch 1 signed with nonce 7 and confirmed.
	tx1, _ := startBatch(t, c)
	if r.lastMinNonce != 0 {
		t.Fatalf("expected initial minNonce=0, got %d", r.lastMinNonce)
	}
	r.receipt = c.receipt(t, tx1)
	requireSuccess(t, c.CheckPendingSweeps(ctx))

	// Batch 2 should request minNonce = 8.
	tx2 := c.ingest(t, c.dep.Address, 80, 105)
	r.balRaw = tx2.RawAmount
	r.signedHash = reviewHash(t)
	r.signedNonce = 8
	requireSuccess(t, c.RunAutoSweepTick(ctx))
	if r.lastMinNonce != 8 {
		t.Fatalf("expected minNonce=8 after confirmed nonce 7, got %d", r.lastMinNonce)
	}
	// Revert batch 2 (nonce 8 still consumed on-chain).
	r.receipt = c.receipt(t, tx2)
	r.receipt.Nonce = 8
	r.receipt.Success = false
	r.receipt.SweptEvents = nil
	requireSuccess(t, c.CheckPendingSweeps(ctx))

	// Batch 3 must request minNonce = 9!
	r.signedHash = reviewHash(t)
	r.signedNonce = 9
	requireSuccess(t, c.RunAutoSweepTick(ctx))
	if r.lastMinNonce != 9 {
		t.Fatalf("expected minNonce=9 after voided nonce 8, got %d", r.lastMinNonce)
	}
}

func TestAutoSweepNo16AddressExemptionAndZeroMicroDustExcluded(t *testing.T) {
	t.Run("16 x 1 wei dust never triggers auto sweep even at minimum threshold", func(t *testing.T) {
		c, r := setupRecovery(t)
		ctx := t.Context()
		r.balByAddr = map[string]string{}
		for i := range 16 {
			dep, err := c.GetOrCreateDepositAccount(ctx, c.app, fmt.Sprintf("dust-%d", i), nil)
			requireSuccess(t, err)
			tx := candidateTransfer(t, dep.Address, 1, 100)
			tx.RawAmount = "1"
			tx.AmountMicroUSD = 0
			_, err = c.IngestConfirmedTransfer(ctx, tx)
			requireSuccess(t, err)
			r.balByAddr[strings.ToLower(dep.Address)] = "1"
		}
		requireSuccess(t, c.db.SetSetting(ctx, gateway.SettingSweepThresholdMicro, "1000000"))
		r.signedHash = reviewHash(t)
		requireSuccess(t, c.RunAutoSweepTick(ctx))
		if r.broadcasts != 0 {
			t.Fatalf("pure zero-micro-USD dust must never trigger auto sweep, got broadcasts=%d", r.broadcasts)
		}
		// Pure zero-micro-USD dust receivers must not consume batch slots even when another receiver meets threshold.
		dep80, err := c.GetOrCreateDepositAccount(ctx, c.app, "real-80", nil)
		requireSuccess(t, err)
		tx80 := c.ingest(t, dep80.Address, 80, 101)
		r.balByAddr[strings.ToLower(dep80.Address)] = tx80.RawAmount
		requireSuccess(t, c.RunAutoSweepTick(ctx))
		if r.broadcasts != 1 || r.lookups != 1 {
			t.Fatalf("pure zero-micro-USD dust consumed auto-sweep slots: broadcasts=%d lookups=%d", r.broadcasts, r.lookups)
		}
		// Manual offline export still permits operator sweep of pure dust.
		plan, err := c.ExportOfflineBatch(ctx, c.app.ID, "bsc", "USDT", "")
		requireSuccess(t, err)
		if plan.ReceiverCount != 16 {
			t.Fatalf("expected manual offline export to include 16 dust receivers, got %d", plan.ReceiverCount)
		}
	})

	t.Run("16 x 1 micro-USD below threshold never triggers auto sweep", func(t *testing.T) {
		c, r := setupRecovery(t)
		ctx := t.Context()
		r.balByAddr = map[string]string{}
		for i := range 16 {
			dep, err := c.GetOrCreateDepositAccount(ctx, c.app, fmt.Sprintf("micro-%d", i), nil)
			requireSuccess(t, err)
			tx := candidateTransfer(t, dep.Address, 1, 100)
			tx.RawAmount = "1000000000000" // 1 micro-USD (18 decimals)
			tx.AmountMicroUSD = 1
			_, err = c.IngestConfirmedTransfer(ctx, tx)
			requireSuccess(t, err)
			r.balByAddr[strings.ToLower(dep.Address)] = tx.RawAmount
		}
		r.signedHash = reviewHash(t)
		requireSuccess(t, c.RunAutoSweepTick(ctx))
		if r.broadcasts != 0 {
			t.Fatalf("16-address exemption must be removed, got broadcasts=%d", r.broadcasts)
		}
	})

	t.Run("normal funds mixed with 1 wei dust verifies and sweeps full raw amount", func(t *testing.T) {
		c, r := setupRecovery(t)
		ctx := t.Context()
		tx := c.ingest(t, c.dep.Address, 80, 100)
		dust := candidateTransfer(t, c.dep.Address, 1, 101)
		dust.RawAmount = "1"
		dust.AmountMicroUSD = 0
		_, err := c.IngestConfirmedTransfer(ctx, dust)
		requireSuccess(t, err)

		fullRaw, _ := new(big.Int).SetString(tx.RawAmount, 10)
		fullRaw.Add(fullRaw, big.NewInt(1))

		// Balance missing the 1 wei dust MUST NOT match!
		r.balRaw = tx.RawAmount
		r.signedHash = reviewHash(t)
		if err := c.RunAutoSweepTick(ctx); err == nil || r.broadcasts != 0 {
			t.Fatalf("accepted partial raw balance missing 1 wei dust: err=%v broadcasts=%d", err, r.broadcasts)
		}
		// Exact full raw balance sweeps both transfers together.
		r.balRaw = fullRaw.String()
		requireSuccess(t, c.RunAutoSweepTick(ctx))
		if r.broadcasts != 1 || countRows(t, c, "SELECT COUNT(*) FROM transfers WHERE sweep_batch_id IS NOT NULL") != 2 {
			t.Fatalf("expected full raw amount sweep of 2 transfers, broadcasts=%d", r.broadcasts)
		}
	})
}

func TestAutoSweepCursorPreservedOnBalanceAndSignFailures(t *testing.T) {
	t.Run("third balance RPC failure does not advance cursor", func(t *testing.T) {
		c, r := setupRecovery(t)
		ctx := t.Context()
		r.balByAddr = map[string]string{}
		for i := range 4 {
			dep, err := c.GetOrCreateDepositAccount(ctx, c.app, fmt.Sprintf("bal-fail-%d", i), nil)
			requireSuccess(t, err)
			tx := c.ingest(t, dep.Address, 20, 100)
			r.balByAddr[strings.ToLower(dep.Address)] = tx.RawAmount
		}
		r.failBalanceAt = 3
		r.signedHash = reviewHash(t)
		if err := c.RunAutoSweepTick(ctx); err == nil || r.broadcasts != 0 {
			t.Fatalf("expected RPC failure on 3rd balance lookup, err=%v broadcasts=%d", err, r.broadcasts)
		}
		// Cursor must NOT have been written.
		if countRows(t, c, "SELECT COUNT(*) FROM system_settings WHERE key LIKE 'sweep_cursor:%' AND value != ''") != 0 {
			t.Fatal("sweep cursor advanced after transient Balance RPC error")
		}
		// Next tick succeeds with all 4 receivers ($80).
		r.failBalanceAt = 0
		requireSuccess(t, c.RunAutoSweepTick(ctx))
		if r.broadcasts != 1 || countRows(t, c, "SELECT COUNT(*) FROM transfers WHERE sweep_batch_id IS NOT NULL") != 4 {
			t.Fatalf("expected all 4 receivers swept after recovery, broadcasts=%d", r.broadcasts)
		}
	})

	t.Run("SignSweep failure does not advance cursor", func(t *testing.T) {
		c, r := setupRecovery(t)
		ctx := t.Context()
		r.balByAddr = map[string]string{}
		for i := range 3 {
			dep, err := c.GetOrCreateDepositAccount(ctx, c.app, fmt.Sprintf("sign-fail-%d", i), nil)
			requireSuccess(t, err)
			tx := c.ingest(t, dep.Address, 20, 100)
			r.balByAddr[strings.ToLower(dep.Address)] = tx.RawAmount
		}
		r.signErr = fmt.Errorf("executor nonce disagreement")
		if err := c.RunAutoSweepTick(ctx); err == nil || r.broadcasts != 0 {
			t.Fatalf("expected SignSweep failure, err=%v broadcasts=%d", err, r.broadcasts)
		}
		if countRows(t, c, "SELECT COUNT(*) FROM system_settings WHERE key LIKE 'sweep_cursor:%' AND value != ''") != 0 {
			t.Fatal("sweep cursor advanced after SignSweep failure")
		}
		r.signErr = nil
		r.signedHash = reviewHash(t)
		requireSuccess(t, c.RunAutoSweepTick(ctx))
		if r.broadcasts != 1 || countRows(t, c, "SELECT COUNT(*) FROM transfers WHERE sweep_batch_id IS NOT NULL") != 3 {
			t.Fatalf("expected all 3 receivers swept after SignSweep recovery, broadcasts=%d", r.broadcasts)
		}
	})
}

func TestAutoSweepSplitBudget40And160MismatchedAnd20(t *testing.T) {
	c, r := setupRecovery(t)
	ctx := t.Context()
	r.balByAddr = map[string]string{}

	// 1 healthy $40 receiver, 160 mismatched $30 receivers, 1 healthy $20 receiver (threshold $50).
	dep40, err := c.GetOrCreateDepositAccount(ctx, c.app, "healthy-40", nil)
	requireSuccess(t, err)
	tx40 := c.ingest(t, dep40.Address, 40, 100)
	r.balByAddr[strings.ToLower(dep40.Address)] = tx40.RawAmount

	for i := range 160 {
		dep, err := c.GetOrCreateDepositAccount(ctx, c.app, fmt.Sprintf("bad-%d", i), nil)
		requireSuccess(t, err)
		_ = c.ingest(t, dep.Address, 30, 100)
		// Not in balByAddr -> observed balance "0" (mismatch!)
	}

	dep20, err := c.GetOrCreateDepositAccount(ctx, c.app, "healthy-20", nil)
	requireSuccess(t, err)
	tx20 := c.ingest(t, dep20.Address, 20, 100)
	r.balByAddr[strings.ToLower(dep20.Address)] = tx20.RawAmount

	r.signedHash = reviewHash(t)
	// Tick 1: checks $40 + 159 mismatched (160 budget), persists carry-over [dep40] + cursor.
	requireSuccess(t, c.RunAutoSweepTick(ctx))
	if r.broadcasts != 0 || r.lookups != 160 {
		t.Fatalf("tick 1 unexpected state: broadcasts=%d lookups=%d", r.broadcasts, r.lookups)
	}
	// Tick 2: live re-verifies dep40, skips 160th mismatched, finds dep20 -> $60 >= $50 -> sweeps!
	requireSuccess(t, c.RunAutoSweepTick(ctx))
	if r.broadcasts != 1 {
		t.Fatalf("tick 2 failed to batch $40 + $20 across 160 mismatches: broadcasts=%d lookups=%d", r.broadcasts, r.lookups)
	}
	batches, err := c.ListSweepBatches(ctx, "", "bsc", "", 10)
	requireSuccess(t, err)
	if len(batches) != 1 || batches[0].TotalMicroUSD != 60_000_000 || batches[0].ItemCount != 2 {
		t.Fatalf("unexpected batch: %+v", batches)
	}
}

func TestAutoSweepCarriedReceiverReverifiedLiveAgainstQuarantine(t *testing.T) {
	c, r := setupRecovery(t)
	ctx := t.Context()
	r.balByAddr = map[string]string{}

	dep40, err := c.GetOrCreateDepositAccount(ctx, c.app, "carry-q-40", nil)
	requireSuccess(t, err)
	tx40 := c.ingest(t, dep40.Address, 40, 100)
	r.balByAddr[strings.ToLower(dep40.Address)] = tx40.RawAmount

	for i := range 160 {
		dep, err := c.GetOrCreateDepositAccount(ctx, c.app, fmt.Sprintf("carry-bad-%d", i), nil)
		requireSuccess(t, err)
		_ = c.ingest(t, dep.Address, 30, 100)
	}

	dep20, err := c.GetOrCreateDepositAccount(ctx, c.app, "carry-q-20", nil)
	requireSuccess(t, err)
	tx20 := c.ingest(t, dep20.Address, 20, 100)
	r.balByAddr[strings.ToLower(dep20.Address)] = tx20.RawAmount

	// Tick 1 carries dep40.
	requireSuccess(t, c.RunAutoSweepTick(ctx))
	if r.broadcasts != 0 {
		t.Fatal("unexpected broadcast on tick 1")
	}

	// Between Tick 1 and Tick 2, dep40 receives a KYT-flagged deposit and is permanently quarantined.
	c.kyt.res = gateway.KYTResult{Status: gateway.KYTStatusFlagged, Summary: "sanctioned", Detail: "{}"}
	_ = c.ingest(t, dep40.Address, 5, 105)

	// Tick 2 MUST drop quarantined dep40 during live re-verification; only dep20 ($20 < $50) remains.
	r.signedHash = reviewHash(t)
	requireSuccess(t, c.RunAutoSweepTick(ctx))
	if r.broadcasts != 0 {
		t.Fatal("quarantined carried receiver was swept")
	}
}

func TestAutoSweepHighValueNotStarvedByMicroReceivers(t *testing.T) {
	c, r := setupRecovery(t)
	ctx := t.Context()
	r.balByAddr = map[string]string{}

	// 40 receivers with $0.50 each created first.
	for i := range 40 {
		dep, err := c.GetOrCreateDepositAccount(ctx, c.app, fmt.Sprintf("tiny-%03d", i), nil)
		requireSuccess(t, err)
		tx := candidateTransfer(t, dep.Address, 1, 100)
		tx.RawAmount = "500000000000000000" // $0.50
		tx.AmountMicroUSD = 500_000
		_, err = c.IngestConfirmedTransfer(ctx, tx)
		requireSuccess(t, err)
		r.balByAddr[strings.ToLower(dep.Address)] = tx.RawAmount
	}
	// 2 receivers with $30 each created last.
	for i := range 2 {
		dep, err := c.GetOrCreateDepositAccount(ctx, c.app, fmt.Sprintf("large-%d", i), nil)
		requireSuccess(t, err)
		tx := c.ingest(t, dep.Address, 30, 100)
		r.balByAddr[strings.ToLower(dep.Address)] = tx.RawAmount
	}

	r.signedHash = reviewHash(t)
	requireSuccess(t, c.RunAutoSweepTick(ctx))
	if r.broadcasts != 1 {
		t.Fatalf("high-value receivers starved by micro receivers: broadcasts=%d", r.broadcasts)
	}
	batches, err := c.ListSweepBatches(ctx, "", "bsc", "", 10)
	requireSuccess(t, err)
	if len(batches) != 1 || batches[0].TotalMicroUSD < 60_000_000 {
		t.Fatalf("expected >= $60 batch including both $30 receivers, got %+v", batches)
	}
}

func TestOfflineExportBalanceMismatchHasStructuredContinuation(t *testing.T) {
	c, r := setupRecovery(t)
	ctx := t.Context()
	r.balByAddr = map[string]string{}
	for i := range 161 {
		dep, err := c.GetOrCreateDepositAccount(ctx, c.app, fmt.Sprintf("off-bad-%d", i), nil)
		requireSuccess(t, err)
		_ = c.ingest(t, dep.Address, 10, 100)
	}
	_, err := c.ExportOfflineBatch(ctx, c.app.ID, "bsc", "USDT", "")
	ae, ok := kit.AsAppError(err)
	if !ok || ae.Code != "balance_mismatch" {
		t.Fatalf("expected balance_mismatch AppError, got %v", err)
	}
	var nextReceiver, skippedCount string
	for _, d := range ae.Details {
		if d.Location == "next_receiver" {
			nextReceiver = d.Value
		}
		if d.Location == "skipped_count" {
			skippedCount = d.Value
		}
	}
	if nextReceiver == "" || skippedCount != "160" {
		t.Fatalf("missing structured continuation details: %+v", ae.Details)
	}
}

func TestSweepEvidenceDistinguishesPendingRevertedUnavailableAndConfirmed(t *testing.T) {
	c, r := setupRecovery(t)
	ctx := t.Context()
	tx, id := startBatch(t, c)

	// 1. RPC timeout -> status="unavailable" with error message, does NOT halt scanner.
	r.receiptErr = context.DeadlineExceeded
	ev, err := c.SweepEvidence(ctx, id)
	requireSuccess(t, err)
	if ev.Status != "unavailable" || ev.Error == "" || len(ev.Data) != 1 {
		t.Fatalf("expected unavailable evidence, got %+v", ev)
	}

	// 2. Unstable / unconfirmed receipt -> status="pending" without error.
	r.receiptErr = gateway.ErrRPCUnstable
	ev, err = c.SweepEvidence(ctx, id)
	requireSuccess(t, err)
	if ev.Status != "pending" || ev.Error != "" {
		t.Fatalf("expected pending evidence, got %+v", ev)
	}

	// 3. Reverted receipt -> status="reverted".
	r.receiptErr = nil
	r.receipt = c.receipt(t, tx)
	r.receipt.Success = false
	r.receipt.SweptEvents = nil
	ev, err = c.SweepEvidence(ctx, id)
	requireSuccess(t, err)
	if ev.Status != "reverted" {
		t.Fatalf("expected reverted evidence, got %+v", ev)
	}

	// 4. Confirmed receipt -> status="confirmed" with observed raw units.
	r.receipt = c.receipt(t, tx)
	ev, err = c.SweepEvidence(ctx, id)
	requireSuccess(t, err)
	if ev.Status != "confirmed" || len(ev.Data) != 1 || len(ev.Data[0].ObservedRaw) != 1 || ev.Data[0].ObservedRaw[0] != tx.RawAmount {
		t.Fatalf("expected confirmed evidence, got %+v", ev)
	}
}

func TestGetClosedOrderLateReviewReturnsAllTransfersAndOrderTerms(t *testing.T) {
	c, _ := setupRecovery(t)
	ctx := t.Context()
	ord, err := c.CreatePaymentOrder(ctx, c.app, gateway.CreateOrderInput{AmountUSD: "10", ExternalOrderID: "late-full"})
	requireSuccess(t, err)
	_, err = c.CancelPaymentOrder(ctx, c.app, ord.ID)
	requireSuccess(t, err)
	t1 := c.ingest(t, ord.Address, 4, 100)
	t2 := c.ingest(t, ord.Address, 6, 101)

	review, err := c.GetClosedOrderLateReview(ctx, ord.ID)
	requireSuccess(t, err)
	if review.Order.AmountMicroUSD != 10_000_000 || review.Order.ClosedReason != "cancelled" || len(review.Transfers) != 2 {
		t.Fatalf("unexpected late review payload: %+v", review)
	}
	ids := map[string]bool{review.Transfers[0].ID: true, review.Transfers[1].ID: true}
	if !ids[t1.ID] || !ids[t2.ID] {
		t.Fatalf("missing expected late transfers: %+v", review.Transfers)
	}
}
