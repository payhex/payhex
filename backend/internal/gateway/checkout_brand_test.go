package gateway_test

import (
	"strings"
	"testing"

	"github.com/payhex/payhex/backend/internal/gateway"
)

func TestPublicBrandIndependentOfApplicationName(t *testing.T) {
	c := setupReview(t, twoProviders)
	ctx := t.Context()
	link, err := c.CreatePaymentLink(ctx, "operator", "", c.app.ID, gateway.CreateLinkInput{
		Slug: "brand-test", Title: "Plan", AmountUSD: "20",
	})
	if err != nil {
		t.Fatal(err)
	}
	_, token, err := c.CreateOrderFromLink(ctx, link.Slug, "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	check := func(name, logo, accent string) {
		t.Helper()
		l, err := c.GetPublicLink(ctx, link.Slug)
		if err != nil {
			t.Fatal(err)
		}
		o, err := c.GetPublicCheckout(ctx, token)
		if err != nil {
			t.Fatal(err)
		}
		if l.BrandName != name || l.BrandLogoURL != logo || l.BrandAccent != accent ||
			o.BrandName != name || o.BrandLogoURL != logo || o.BrandAccent != accent {
			t.Fatalf("unexpected brand on link %q/%q/%q or checkout %q/%q/%q",
				l.BrandName, l.BrandLogoURL, l.BrandAccent, o.BrandName, o.BrandLogoURL, o.BrandAccent)
		}
	}
	check("", "", "graphite")
	brand, logo, color := "Store Pay", "https://shop.example/icon.png", "blue"
	if _, err := c.UpdateApp(ctx, "operator", "", c.app.ID, gateway.UpdateAppInput{
		BrandName: &brand, BrandLogoURL: &logo, BrandAccent: &color,
	}); err != nil {
		t.Fatal(err)
	}
	check(brand, logo, color)
	internal := "production-account"
	if _, err := c.UpdateApp(ctx, "operator", "", c.app.ID, gateway.UpdateAppInput{Name: &internal}); err != nil {
		t.Fatal(err)
	}
	check(brand, logo, color)
	for _, value := range []string{"http://example.org/logo.png", "javascript:alert(1)", "https://user:pass@example.org/a"} {
		if _, err := c.UpdateApp(ctx, "operator", "", c.app.ID, gateway.UpdateAppInput{BrandLogoURL: &value}); err == nil {
			t.Errorf("unexpected logo accepted %q", value)
		}
	}
	invalid := "url(test)"
	if _, err := c.UpdateApp(ctx, "operator", "", c.app.ID, gateway.UpdateAppInput{BrandAccent: &invalid}); err == nil {
		t.Error("invalid brand accent accepted")
	}
	longName := strings.Repeat("a", 81)
	if _, err := c.UpdateApp(ctx, "operator", "", c.app.ID, gateway.UpdateAppInput{BrandName: &longName}); err == nil {
		t.Error("oversized brand name accepted")
	}
	longLogo := "https://shop.example/" + strings.Repeat("a", 500) + ".png"
	if _, err := c.UpdateApp(ctx, "operator", "", c.app.ID, gateway.UpdateAppInput{BrandLogoURL: &longLogo}); err == nil {
		t.Error("oversized brand logo url accepted")
	}
	check(brand, logo, color)
	empty := ""
	if _, err := c.UpdateApp(ctx, "operator", "", c.app.ID, gateway.UpdateAppInput{BrandName: &empty, BrandLogoURL: &empty}); err != nil {
		t.Fatal(err)
	}
	check("", "", color)
}

func TestApplicationScope(t *testing.T) {
	c := setupReview(t, twoProviders)
	ctx := t.Context()
	other, err := c.CreateApp(ctx, "operator", "", gateway.CreateAppInput{
		Name: "Second", MinDepositMicroUSD: 1_000_000, BrandAccent: "indigo",
	})
	if err != nil || other.App.BrandAccent != "indigo" {
		t.Fatalf("create app: %v", err)
	}
	c.ingest(t, c.dep.Address, 10, 100)
	// A pending transfer blocks sweeping that receiver. Use a separate deposit account.
	pendingAccount, err := c.GetOrCreateDepositAccount(ctx, c.app, "other-buyer", nil)
	if err != nil {
		t.Fatal(err)
	}
	c.rpc.candidate = candidateTransfer(t, pendingAccount.Address, 5, 201)
	c.rpc.candidate.Confirmations = 1
	if _, err := c.CheckTx(ctx, c.app.ID, "bsc", c.rpc.candidate.TxHash); err != nil {
		t.Fatal(err)
	}

	for _, scope := range []struct {
		id            string
		apps, matches int64
	}{{"", 2, 1}, {c.app.ID, 1, 1}, {other.App.ID, 1, 0}, {"unknown", 0, 0}} {
		overview, err := c.Overview(ctx, scope.id)
		if err != nil || overview.ActiveApps != scope.apps || overview.TodayCreditedCount != scope.matches ||
			overview.TodayCreditedMicroUSD != 10_000_000*scope.matches || overview.UnsweptCleanMicroUSD != 10_000_000*scope.matches {
			t.Fatalf("overview scope %q: %+v, %v", scope.id, overview, err)
		}
		summary, err := c.SweepSummary(ctx, scope.id)
		if err != nil || len(summary.Groups) != int(scope.matches) {
			t.Fatalf("sweep summary scope %q: %+v, %v", scope.id, summary, err)
		}
		pending, err := c.ListPendingTransfers(ctx, scope.id, 1)
		if err != nil || len(pending) != int(scope.matches) {
			t.Fatalf("pending scope %q: %+v, %v", scope.id, pending, err)
		}
	}

	c.kyt.res = gateway.KYTResult{Status: "flagged", Summary: "flagged", Detail: "{}"}
	c.ingest(t, c.dep.Address, 5, 103)
	for id, matches := range map[string]int64{"": 1, c.app.ID: 1, other.App.ID: 0} {
		page, err := c.ListQuarantinedReceivers(ctx, id, "", 1)
		if err != nil || page.Total != matches || len(page.Data) != int(matches) {
			t.Fatalf("quarantine scope %q: %+v, %v", id, page, err)
		}
		overview, err := c.Overview(ctx, id)
		if err != nil || overview.QuarantinedAddresses != matches || overview.PendingReviews != matches ||
			overview.QuarantinedUnsweptMicro != 15_000_000*matches {
			t.Fatalf("quarantine overview scope %q: %+v, %v", id, overview, err)
		}
	}
}
