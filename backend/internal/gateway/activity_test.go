package gateway_test

import (
	"testing"
	"time"

	"github.com/payhex/payhex/backend/internal/adapter/evm"
	"github.com/payhex/payhex/backend/internal/gateway"
	"github.com/payhex/payhex/backend/internal/store"
)

func TestAdminActivityAndQueue(t *testing.T) {
	c := setupReview(t, twoProviders)
	ctx := t.Context()
	c.kyt.res = gateway.KYTResult{Status: "error", Detail: "{}"}
	a := c.ingest(t, c.dep.Address, 5, 101)
	b := c.ingest(t, c.dep.Address, 10, 102)
	// Equal timestamps must paginate by ID with no overlap.
	const at = "2025-01-01T00:00:00Z"
	if _, err := c.db.Writer.Exec("UPDATE transfers SET created_at=?", at); err != nil {
		t.Fatal(err)
	}
	first, err := c.ReviewQueue(ctx, c.app.ID, "kyt_error", 0, 0, "", 1)
	if err != nil || !first.HasMore || len(first.Data) != 1 || first.Data[0].CanApprove {
		t.Fatalf("first review page: %+v %v", first, err)
	}
	second, err := c.ReviewQueue(ctx, c.app.ID, "kyt_error", 0, 0, first.NextCursor, 1)
	if err != nil || second.HasMore || len(second.Data) != 1 || second.Data[0].ID <= first.Data[0].ID {
		t.Fatalf("second review page: %+v %v", second, err)
	}
	filtered, err := c.ReviewQueue(ctx, c.app.ID, "kyt_error", 6000000, 10000000, "", 1)
	if err != nil || len(filtered.Data) != 1 || filtered.Data[0].ID != b.ID {
		t.Fatalf("amount filter: %+v %v", filtered, err)
	}
	if _, err = c.ReviewQueue(ctx, c.app.ID, "", 5, 4, "", 1); err == nil {
		t.Fatal("inverted amount range accepted")
	}
	if _, err = c.TransferActivity(ctx, "another-app", a.ID); err == nil {
		t.Fatal("ignored app scope")
	}
	c.kyt.res = gateway.KYTResult{}
	if _, err = c.RecheckTransferKYT(ctx, "operator", "", a.ID, "retry"); err != nil {
		t.Fatal(err)
	}
	activity, err := c.TransferActivity(ctx, c.app.ID, a.ID)
	if err != nil || activity.Transfer.Status != "credited" || len(activity.Reviews) != 1 || len(activity.Notifications) != 2 {
		t.Fatalf("unexpected transfer activity: %+v %v", activity, err)
	}
	audit, err := c.ListAuditLogs(ctx, "", activity.Reviews[0].ID, "", 10)
	if err != nil || len(audit.Data) != 1 || audit.Data[0].EntityID != a.ID {
		t.Fatalf("wrong audit record: %+v %v", audit, err)
	}
	for _, n := range activity.Notifications {
		if n.EventID != "evt_rev_"+a.ID && n.EventID != "evt_dep_"+a.ID {
			t.Fatalf("unrelated event: %+v", n)
		}
		page, err := c.ListWebhookDeliveries(ctx, c.app.ID, "", "", n.ID, "", 10)
		if err != nil || len(page.Data) != 1 || page.Data[0].EventID != n.EventID {
			t.Fatalf("notification deep link: %v", err)
		}
	}
	overview, err := c.Overview(ctx, c.app.ID)
	if err != nil || overview.PendingReviews != 1 || overview.OldestReviewAt != at {
		t.Fatalf("wrong oldest review: %+v %v", overview, err)
	}
}

func TestAttentionSweepsBeforeLimit(t *testing.T) {
	c := setupReview(t, twoProviders)
	ctx := t.Context()
	for i, id := range []string{"fresh", "stale"} {
		now := time.Now().UTC().Add(-time.Duration(i) * 10 * time.Minute).Format(time.RFC3339)
		nonce := int64(i)
		err := c.db.Write(ctx).CreateSweepBatch(ctx, store.CreateSweepBatchParams{
			ID: id, SenderAddress: testVault, Nonce: &nonce, AppID: c.app.ID, ChainCode: "bsc", TokenSymbol: "USDT", TokenContract: evm.BSCUSDTContractHex,
			VaultAddress: testVault, Mode: "offline", TxHash: reviewHash(t), TotalMicroUsd: 1000000, ItemCount: 1, Status: "pending", CreatedAt: now, UpdatedAt: now,
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	batches, err := c.ListSweepBatches(ctx, " "+c.app.ID+" ", "", " NEEDS_ATTENTION ", 1)
	if err != nil || len(batches) != 1 || batches[0].ID != "stale" || !batches[0].NeedsAttention {
		t.Fatalf("wrong batch: %+v %v", batches, err)
	}
	if _, err := c.AdminSweepBatch(ctx, "other", batches[0].ID); err == nil {
		t.Fatal("batch ignored app scope")
	}
	detail, err := c.AdminSweepBatch(ctx, c.app.ID, batches[0].ID)
	if err != nil || detail.ID != batches[0].ID {
		t.Fatalf("batch detail: %+v %v", detail, err)
	}
	overview, err := c.Overview(ctx, c.app.ID)
	if err != nil || overview.AttentionSweeps != 1 {
		t.Fatalf("wrong attention count: %d %v", overview.AttentionSweeps, err)
	}
}

func TestOrderActivitySeparatesPaymentAndOrderEvents(t *testing.T) {
	c := setupReview(t, twoProviders)
	ctx := t.Context()
	order, err := c.CreatePaymentOrder(ctx, c.app, gateway.CreateOrderInput{ExternalOrderID: "external-1", AmountUSD: "20.00"})
	if err != nil {
		t.Fatal(err)
	}
	first := c.ingest(t, order.Address, 10, 101)
	second := c.ingest(t, order.Address, 10, 102)
	for _, tx := range []store.Transfer{first, second} {
		activity, err := c.TransferActivity(ctx, c.app.ID, tx.ID)
		if err != nil {
			t.Fatal(err)
		}
		var partial, paid bool
		for _, n := range activity.Notifications {
			if n.EventType == "order.partial" && !n.OrderLevel {
				partial = true
			}
			if n.EventType == "order.paid" && n.OrderLevel {
				paid = true
			}
		}
		if !paid || partial != (tx.ID == first.ID) {
			t.Fatalf("wrong notification scope for %s: %+v", tx.ID, activity.Notifications)
		}
	}
}

func TestOrderForceMarkPaidAppearsInCreditedTransferActivity(t *testing.T) {
	c := setupReview(t, twoProviders)
	ctx := t.Context()
	order, err := c.CreatePaymentOrder(ctx, c.app, gateway.CreateOrderInput{ExternalOrderID: "external-force-1", AmountUSD: "20.00"})
	if err != nil {
		t.Fatal(err)
	}
	partial := c.ingest(t, order.Address, 19, 101)
	if _, err := c.AdminForceMarkPaid(ctx, "operator", "", order.ID, "accepted exchange fee shortfall"); err != nil {
		t.Fatal(err)
	}
	activity, err := c.TransferActivity(ctx, " "+c.app.ID+" ", partial.ID)
	if err != nil {
		t.Fatal(err)
	}
	var sawForcePaid bool
	for _, r := range activity.Reviews {
		if r.Action == "orders.force_mark_paid" && r.Actor == "operator" {
			sawForcePaid = true
		}
	}
	if !sawForcePaid {
		t.Fatalf("expected orders.force_mark_paid in transfer activity reviews, got %+v", activity.Reviews)
	}
}
