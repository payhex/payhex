package kyt

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/payhex/payhex/backend/internal/gateway"
	"github.com/payhex/payhex/backend/internal/kit"
)

type stubOracle struct {
	hit bool
	err error
}

func (o stubOracle) IsSanctioned(_ context.Context, _, _, _ string) (bool, error) {
	return o.hit, o.err
}

func (o stubOracle) SanctionsOracle(code string) string {
	return "0x40c57923924b5c5c5455c48d93317139addac8fb"
}
func testClient(oracle SanctionsChecker, url string) *Client {
	c := NewClient(oracle, kit.Config{DevMode: true, RPCBSC: "http://rpc.local"})
	c.goplusBaseURL = url
	return c
}
func TestDualFailClosedKYT(t *testing.T) {
	gpClean := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"code":1,"result":{"sanctioned":"0","phishing_activities":"0","mixer":"0"}}`))
	}))
	defer gpClean.Close()

	// 1. Both clean -> clean
	c := testClient(stubOracle{hit: false}, gpClean.URL)
	res, err := c.CheckKYT(context.Background(), gateway.KYTRequest{
		ChainID: 56,
		Address: "0x70997970c51812dc3a010c7d01b50e0d17dc79c8",
		Chain:   "bsc",
	})
	if err != nil || res.Status != gateway.KYTStatusClean {
		t.Fatalf("expected clean, got %+v err=%v", res, err)
	}

	// 2. Oracle hit -> flagged
	cHit := testClient(stubOracle{hit: true}, gpClean.URL)
	res, _ = cHit.CheckKYT(context.Background(), gateway.KYTRequest{
		ChainID: 56,
		Address: "0x70997970c51812dc3a010c7d01b50e0d17dc79c8",
		Chain:   "bsc",
	})
	if res.Status != gateway.KYTStatusFlagged {
		t.Fatalf("expected flagged, got %+v", res)
	}

	// 3. Oracle error -> Fail-Closed error
	cErr := testClient(stubOracle{err: errors.New("rpc timeout")}, gpClean.URL)
	res, _ = cErr.CheckKYT(context.Background(), gateway.KYTRequest{
		ChainID: 56,
		Address: "0x70997970c51812dc3a010c7d01b50e0d17dc79c8",
		Chain:   "bsc",
	})
	if res.Status != gateway.KYTStatusError {
		t.Fatalf("expected error (fail-closed), got %+v", res)
	}
}

func TestMalformedRiskFlagBlocksCredit(t *testing.T) {
	gp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"code":1,"result":{"sanctioned":"unknown"}}`))
	}))
	defer gp.Close()
	res, _ := testClient(stubOracle{}, gp.URL).CheckKYT(t.Context(), gateway.KYTRequest{
		ChainID: 56, Chain: "bsc", Address: "0x70997970c51812dc3a010c7d01b50e0d17dc79c8",
	})
	if res.Status != gateway.KYTStatusError {
		t.Fatalf("invalid response accepted: %+v", res)
	}
}
