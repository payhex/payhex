package kyt

import (
	"bytes"
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/payhex/payhex/backend/internal/adapter/httpx"
	"github.com/payhex/payhex/backend/internal/gateway"
	"github.com/payhex/payhex/backend/internal/kit"
)

const (
	defaultGoPlusBaseURL = "https://api.gopluslabs.io"

	kytTotalBudget       = 22 * time.Second
	kytGoPlusBudget      = 10 * time.Second
	kytChainalysisBudget = 10 * time.Second
	kytPerRPCTimeout     = 2500 * time.Millisecond
)

var goplusRiskFields = []string{
	"sanctioned",
	"stealing_attack",
	"phishing_activities",
	"money_laundering",
	"darkweb_transactions",
	"blacklist_doubt",
	"malicious_mining_activities",
	"mixer",
	"cybercrime",
	"honeypot_related_address",
	"financial_crime",
	"fake_kyc",
	"blackmail_activities",
}

// SanctionsChecker abstracts on-chain Chainalysis Oracle lookup (implemented by adapter/evm.Client, zero duplicate eth_call).
type SanctionsChecker interface {
	IsSanctioned(ctx context.Context, rpcURL, oracleHex, addrHex string) (bool, error)
	SanctionsOracle(code string) string
}

// Client implements Dual Fail-Closed KYT (GoPlus Address Security + Chainalysis OFAC Oracle).
type Client struct {
	cfg           kit.Config
	hc            *httpx.Client
	oracle        SanctionsChecker
	goplusBaseURL string

	mu          sync.Mutex
	credHash    [32]byte
	accessToken string
	tokenExp    time.Time
}

func NewClient(oracle SanctionsChecker, cfg kit.Config) *Client {
	return &Client{
		cfg: cfg, hc: httpx.New(10*time.Second, cfg.DevMode),
		oracle:        oracle,
		goplusBaseURL: defaultGoPlusBaseURL,
	}
}

func (c *Client) oracleConfig(chain string) (string, []string) {
	if c.oracle == nil {
		return "", nil
	}
	for _, code := range []string{chain, gateway.ChainArbitrum, gateway.ChainBSC, gateway.ChainPolygon} {
		oracle := c.oracle.SanctionsOracle(code)
		if oracle == "" {
			continue
		}
		if sources := c.cfg.RPCURLsForChain(code); len(sources) > 0 {
			return oracle, sources
		}
	}
	return "", nil
}

func (c *Client) CheckKYT(ctx context.Context, req gateway.KYTRequest) (gateway.KYTResult, error) {
	addr, ok := kit.NormalizeAddress(req.Address)
	if !ok {
		return gateway.KYTResult{Status: gateway.KYTStatusError, Summary: "invalid_address", Detail: `{"error":"invalid address"}`}, nil
	}
	if req.ChainID == 0 {
		return gateway.KYTResult{Status: gateway.KYTStatusError, Summary: "missing_chain_id", Detail: `{"error":"missing chain_id"}`}, nil
	}

	kytCtx, cancel := context.WithTimeout(ctx, kytTotalBudget)
	defer cancel()

	gpCtx, gpCancel := context.WithTimeout(kytCtx, kytGoPlusBudget)
	gpHits, gpErr := c.queryGoPlus(gpCtx, req.ChainID, c.cfg.GoPlusAppKey, c.cfg.GoPlusAppSecret, addr)
	gpCancel()

	oracleHex, sources := c.oracleConfig(req.Chain)
	var (
		sancHit bool
		sancErr error
	)
	if c.oracle == nil || len(sources) == 0 {
		sancErr = fmt.Errorf("chainalysis oracle rpc not configured")
	} else {
		oracleCtx, oracleCancel := context.WithTimeout(kytCtx, kytChainalysisBudget)
		for _, rpcURL := range sources {
			if oracleCtx.Err() != nil {
				sancErr = oracleCtx.Err()
				break
			}
			callCtx, callCancel := context.WithTimeout(oracleCtx, kytPerRPCTimeout)
			sancHit, sancErr = c.oracle.IsSanctioned(callCtx, rpcURL, oracleHex, addr)
			callCancel()
			if sancErr == nil {
				break
			}
		}
		oracleCancel()
	}

	detail := map[string]any{
		"address":             addr,
		"chain_id":            req.ChainID,
		"goplus_checked":      gpErr == nil,
		"goplus_hits":         gpHits,
		"chainalysis_checked": sancErr == nil,
		"chainalysis_hit":     sancHit,
	}
	if gpErr != nil {
		detail["goplus_error"] = kit.RedactSensitive(gpErr.Error())
	}
	if sancErr != nil {
		detail["chainalysis_error"] = kit.RedactSensitive(sancErr.Error())
	}
	detailJSON, _ := json.Marshal(detail)

	var reasons []string
	if sancHit {
		reasons = append(reasons, "chainalysis_sanctioned")
	}
	for _, h := range gpHits {
		reasons = append(reasons, "goplus:"+h)
	}
	if len(reasons) > 0 {
		return gateway.KYTResult{Status: gateway.KYTStatusFlagged, Summary: strings.Join(reasons, ","), Detail: string(detailJSON)}, nil
	}
	if gpErr != nil || sancErr != nil {
		var errs []string
		if gpErr != nil {
			errs = append(errs, "goplus_unavailable")
		}
		if sancErr != nil {
			errs = append(errs, "chainalysis_unavailable")
		}
		return gateway.KYTResult{Status: gateway.KYTStatusError, Summary: strings.Join(errs, ","), Detail: string(detailJSON)}, nil
	}
	return gateway.KYTResult{Status: gateway.KYTStatusClean, Summary: "clean", Detail: string(detailJSON)}, nil
}

func (c *Client) resolveGoPlusAuth(ctx context.Context, appKey, appSecret string) (string, error) {
	appKey = strings.TrimSpace(appKey)
	appSecret = strings.TrimSpace(appSecret)
	if appKey == "" && appSecret == "" {
		return "", nil
	}
	if appKey == "" || appSecret == "" {
		return "", fmt.Errorf("incomplete goplus credentials")
	}
	ch := sha256.Sum256([]byte(appKey + "\x00" + appSecret))
	c.mu.Lock()
	if c.accessToken != "" && c.credHash == ch && time.Now().Before(c.tokenExp) {
		tok := c.accessToken
		c.mu.Unlock()
		return "Bearer " + tok, nil
	}
	c.mu.Unlock()

	ts := time.Now().Unix()
	sum := sha1.Sum([]byte(appKey + strconv.FormatInt(ts, 10) + appSecret))
	bodyReq, _ := json.Marshal(map[string]any{
		"app_key": appKey,
		"time":    ts,
		"sign":    hex.EncodeToString(sum[:]),
	})
	status, body, err := c.hc.Do(ctx, http.MethodPost, c.goplusBaseURL+"/api/v1/token", map[string]string{"Content-Type": "application/json"}, bodyReq)
	if err != nil {
		return "", fmt.Errorf("goplus token: %w", err)
	}
	if status != http.StatusOK {
		return "", fmt.Errorf("goplus token http %d", status)
	}
	var parsed struct {
		Code   int `json:"code"`
		Result struct {
			AccessToken string `json:"access_token"`
			ExpiresIn   int64  `json:"expires_in"`
		} `json:"result"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return "", err
	}
	tok := strings.TrimSpace(parsed.Result.AccessToken)
	if parsed.Code != 1 || tok == "" {
		return "", fmt.Errorf("goplus token code %d", parsed.Code)
	}
	ttl := time.Hour
	if parsed.Result.ExpiresIn > 180 {
		ttl = time.Duration(parsed.Result.ExpiresIn-120) * time.Second
	}
	c.mu.Lock()
	c.credHash = ch
	c.accessToken = tok
	c.tokenExp = time.Now().Add(ttl)
	c.mu.Unlock()
	return "Bearer " + tok, nil
}

func (c *Client) queryGoPlus(ctx context.Context, chainID uint64, appKey, appSecret, addr string) ([]string, error) {
	auth, err := c.resolveGoPlusAuth(ctx, appKey, appSecret)
	if err != nil {
		return nil, err
	}
	hdrs := map[string]string{}
	if auth != "" {
		hdrs["Authorization"] = auth
	}
	endpoint := fmt.Sprintf("%s/api/v1/address_security/%s?chain_id=%s", c.goplusBaseURL, addr, strconv.FormatUint(chainID, 10))
	status, body, err := c.hc.Do(ctx, http.MethodGet, endpoint, hdrs, nil)
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, fmt.Errorf("goplus http %d", status)
	}
	var parsed struct {
		Code   int            `json:"code"`
		Result map[string]any `json:"result"`
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	if err := dec.Decode(&parsed); err != nil {
		return nil, err
	}
	if parsed.Code != 1 || parsed.Result == nil {
		return nil, fmt.Errorf("goplus code %d", parsed.Code)
	}
	var hits []string
	recognized := 0
	for _, field := range goplusRiskFields {
		v, ok := parsed.Result[field]
		if !ok || v == nil {
			continue
		}
		recognized++
		switch v {
		case "1", json.Number("1"), true:
			hits = append(hits, field)
		case "0", json.Number("0"), false:
		default:
			return nil, fmt.Errorf("goplus invalid risk field %s", field)
		}
	}
	if recognized == 0 {
		return nil, fmt.Errorf("goplus response missing risk fields")
	}
	slices.Sort(hits)
	return hits, nil
}
