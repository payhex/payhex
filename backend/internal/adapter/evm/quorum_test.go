package evm

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/payhex/payhex/backend/internal/gateway"
	"github.com/payhex/payhex/backend/internal/kit"
)

// No network. Two JSON-RPC fixtures report internally consistent alternative chain tips.
type fixtureTransport struct {
	different bool
	depth     uint64
}

func (f fixtureTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	var q struct {
		ID     int    `json:"id"`
		Method string `json:"method"`
	}
	if err := json.NewDecoder(r.Body).Decode(&q); err != nil {
		return nil, err
	}
	salt := int64(1)
	if f.different && r.URL.Host == "b.invalid" {
		salt = 2
	}
	header := &types.Header{Number: big.NewInt(100), Difficulty: big.NewInt(0), Extra: []byte{byte(salt)}}
	hash := common.HexToHash("0x01")
	var v any
	switch q.Method {
	case "eth_chainId":
		v = "0x38"
	case "eth_call":
		v = fmt.Sprintf("0x%064x", salt)
	case "eth_blockNumber":
		v = fmt.Sprintf("0x%x", 99+f.depth)
	case "eth_getBlockByNumber":
		v = header
	case "eth_getTransactionReceipt":
		lg := &types.Log{Address: common.HexToAddress(BSCUSDTContractHex), BlockHash: header.Hash(), BlockNumber: 100, TxHash: hash, Topics: []common.Hash{transferEventID, common.HexToHash("0x42"), common.HexToHash("0x43")}, Data: common.LeftPadBytes(big.NewInt(1000000000000000000).Bytes(), 32)}
		v = &types.Receipt{TxHash: hash, BlockNumber: header.Number, BlockHash: header.Hash(), Status: 1, Logs: []*types.Log{lg}}
	default:
		return nil, fmt.Errorf("unexpected method %s", q.Method)
	}
	payload, err := json.Marshal(map[string]any{"id": q.ID, "jsonrpc": "2.0", "result": v})
	if err != nil {
		return nil, err
	}
	return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(payload)), Header: make(http.Header), Request: r}, nil
}
func TestRPCConflictClassification(t *testing.T) {
	c := NewClient(kit.Config{RPCBSC: "https://a.invalid,https://b.invalid"})
	spec, _ := c.ChainSpec("bsc")
	for _, depth := range []uint64{1, uint64(spec.MinConfirmations)} {
		for _, different := range []bool{false, true} {
			c.hc.HTTPClient().Transport = fixtureTransport{different, depth}
			rows, err := c.Transfers(t.Context(), spec, common.HexToHash("0x01").Hex())
			t.Logf("depth=%d threshold=%d different=%v rows=%d error=%v", depth, spec.MinConfirmations, different, len(rows), err)
			want := errUnstable
			if depth >= uint64(spec.MinConfirmations) {
				want = gateway.ErrRPCDisagreement
			}
			if different && !errors.Is(err, want) {
				t.Fatal("unexpected RPC classification", err)
			}
			if !different && (err != nil || len(rows) != 1 || rows[0].Confirmations != int64(depth)) {
				t.Fatal("control failed", err)
			}
		}
	}
	_, err := c.Balance(t.Context(), "bsc", BSCUSDTContractHex, common.HexToAddress("0x43").Hex())
	t.Logf("different latest balances: %v", err)
	if !errors.Is(err, errUnstable) {
		t.Fatal("unexpected RPC classification", err)
	}
}

type statusReceiptTransport struct {
	depth        uint64
	withLogs     bool
	bStatus      uint64
	bDiffBlock   bool
	thirdQueried bool
}

func (f *statusReceiptTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	var q struct {
		ID     int    `json:"id"`
		Method string `json:"method"`
	}
	if err := json.NewDecoder(r.Body).Decode(&q); err != nil {
		return nil, err
	}
	if r.URL.Host == "c.invalid" {
		f.thirdQueried = true
	}
	extra := byte(1)
	if f.bDiffBlock && r.URL.Host == "b.invalid" {
		extra = 2
	}
	header := &types.Header{Number: big.NewInt(100), Difficulty: big.NewInt(0), Extra: []byte{extra}}
	hash := common.HexToHash("0x02")
	var v any
	switch q.Method {
	case "eth_chainId":
		v = "0x38"
	case "eth_blockNumber":
		v = fmt.Sprintf("0x%x", 99+f.depth)
	case "eth_getBlockByNumber":
		v = header
	case "eth_getTransactionReceipt":
		status := uint64(1)
		if r.URL.Host == "b.invalid" || r.URL.Host == "d.invalid" {
			status = f.bStatus
		}
		logs := []*types.Log{}
		if f.withLogs && status == 1 {
			logs = []*types.Log{{
				Address:     common.HexToAddress(BSCUSDTContractHex),
				BlockHash:   header.Hash(),
				BlockNumber: 100,
				TxHash:      hash,
				Topics:      []common.Hash{transferEventID, common.HexToHash("0x42"), common.HexToHash("0x43")},
				Data:        common.LeftPadBytes(big.NewInt(1000000000000000000).Bytes(), 32),
			}}
		}
		v = &types.Receipt{TxHash: hash, BlockNumber: header.Number, BlockHash: header.Hash(), Status: status, Logs: logs}
	default:
		return nil, fmt.Errorf("unexpected method %s", q.Method)
	}
	payload, err := json.Marshal(map[string]any{"id": q.ID, "jsonrpc": "2.0", "result": v})
	if err != nil {
		return nil, err
	}
	return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(payload)), Header: make(http.Header), Request: r}, nil
}

func TestTransfersReceiptStatusAndEmptyLogsDisagreement(t *testing.T) {
	hash := common.HexToHash("0x02").Hex()
	for _, tc := range []struct {
		name       string
		rpcs       string
		depth      uint64
		withLogs   bool
		bStatus    uint64
		bDiffBlock bool
		wantErr    error
	}{
		{"confirmed success with logs vs revert", "https://a.invalid,https://b.invalid,https://c.invalid", 15, true, 0, false, gateway.ErrRPCDisagreement},
		{"confirmed revert vs success with logs", "https://b.invalid,https://a.invalid,https://c.invalid", 15, true, 0, false, gateway.ErrRPCDisagreement},
		{"confirmed success empty logs vs revert", "https://a.invalid,https://b.invalid,https://c.invalid", 15, false, 0, false, gateway.ErrRPCDisagreement},
		{"confirmed empty logs different block hash", "https://a.invalid,https://b.invalid,https://c.invalid", 15, false, 1, true, gateway.ErrRPCDisagreement},
		{"unconfirmed success vs revert", "https://a.invalid,https://b.invalid", 1, true, 0, false, errUnstable},
		{"confirmed both reverted agree", "https://a.invalid,https://b.invalid", 15, false, 0, false, nil},
		{"confirmed both empty success agree", "https://a.invalid,https://b.invalid", 15, false, 1, false, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.wantErr == nil {
				c := NewClient(kit.Config{RPCBSC: tc.rpcs})
				spec, _ := c.ChainSpec("bsc")
				tr := &statusReceiptTransport{depth: tc.depth, withLogs: false, bStatus: tc.bStatus}
				if tc.bStatus == 0 {
					// Make both hosts return status=0 by using b.invalid and a second host with status=0
					c = NewClient(kit.Config{RPCBSC: "https://b.invalid,https://d.invalid"})
					tr = &statusReceiptTransport{depth: tc.depth, withLogs: false, bStatus: 0}
				}
				c.hc.HTTPClient().Transport = tr
				rows, err := c.Transfers(t.Context(), spec, hash)
				if err != nil || len(rows) != 0 {
					t.Fatalf("expected empty agreement, got rows=%d err=%v", len(rows), err)
				}
				return
			}
			c := NewClient(kit.Config{RPCBSC: tc.rpcs})
			spec, _ := c.ChainSpec("bsc")
			tr := &statusReceiptTransport{depth: tc.depth, withLogs: tc.withLogs, bStatus: tc.bStatus, bDiffBlock: tc.bDiffBlock}
			c.hc.HTTPClient().Transport = tr
			_, err := c.Transfers(t.Context(), spec, hash)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("got err=%v want %v", err, tc.wantErr)
			}
			if tr.thirdQueried {
				t.Fatalf("third RPC should not be consulted after receipt disagreement")
			}
		})
	}
}

type nonceHostCfg struct {
	chainID string
	latest  uint64
	pending uint64
}

type nonceSweepTransport struct {
	hosts map[string]nonceHostCfg
}

func (n *nonceSweepTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	var q struct {
		ID     int               `json:"id"`
		Method string            `json:"method"`
		Params []json.RawMessage `json:"params"`
	}
	if err := json.NewDecoder(r.Body).Decode(&q); err != nil {
		return nil, err
	}
	cfg := n.hosts[r.URL.Host]
	var v any
	switch q.Method {
	case "eth_chainId":
		if cfg.chainID != "" {
			v = cfg.chainID
		} else {
			v = "0x38"
		}
	case "eth_getTransactionCount":
		var tag string
		_ = json.Unmarshal(q.Params[1], &tag)
		if tag == "pending" {
			v = fmt.Sprintf("0x%x", cfg.pending)
		} else {
			v = fmt.Sprintf("0x%x", cfg.latest)
		}
	case "eth_estimateGas":
		v = "0x30d40" // 200000
	case "eth_gasPrice":
		v = "0x3b9aca00" // 1 gwei
	case "eth_maxPriorityFeePerGas":
		v = "0x3b9aca00"
	case "eth_getBlockByNumber":
		v = &types.Header{Number: big.NewInt(100), Difficulty: big.NewInt(0), BaseFee: big.NewInt(1_000_000_000)}
	default:
		return nil, fmt.Errorf("unexpected method %s", q.Method)
	}
	payload, err := json.Marshal(map[string]any{"id": q.ID, "jsonrpc": "2.0", "result": v})
	if err != nil {
		return nil, err
	}
	return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(payload)), Header: make(http.Header), Request: r}, nil
}

func TestSignSweepDualRPCNonceEvidence(t *testing.T) {
	privHex := "ac0974bec39a17e36ba4a6b4d238ff944bacb478cbed5efcae784d7bf4f2ff80"
	keyFile := filepath.Join(t.TempDir(), "exec.key")
	if err := os.WriteFile(keyFile, []byte(privHex+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	baseClient := NewClient(kit.Config{ExecutorKeyFile: keyFile})
	executor, err := baseClient.ExecutorAddress()
	if err != nil {
		t.Fatal(err)
	}
	call := gateway.BatchSweepCall{
		ToAddress: "0x2000000000000000000000000000000000000002",
		Calldata:  "0x1234",
	}

	t.Run("agrees on latest equals pending and >= minNonce", func(t *testing.T) {
		c := NewClient(kit.Config{ExecutorKeyFile: keyFile, RPCBSC: "https://a.invalid,https://b.invalid"})
		spec, _ := c.ChainSpec("bsc")
		c.hc.HTTPClient().Transport = &nonceSweepTransport{hosts: map[string]nonceHostCfg{
			"a.invalid": {latest: 7, pending: 7},
			"b.invalid": {latest: 7, pending: 7},
		}}
		signed, err := c.SignSweep(t.Context(), spec, executor, 7, call)
		if err != nil || signed.Nonce != 7 || signed.TxHash == "" {
			t.Fatalf("expected signed tx with nonce 7, got %+v err=%v", signed, err)
		}
	})

	t.Run("stops on untracked mempool tx pending != latest", func(t *testing.T) {
		c := NewClient(kit.Config{ExecutorKeyFile: keyFile, RPCBSC: "https://a.invalid,https://b.invalid,https://c.invalid"})
		spec, _ := c.ChainSpec("bsc")
		c.hc.HTTPClient().Transport = &nonceSweepTransport{hosts: map[string]nonceHostCfg{
			"a.invalid": {latest: 7, pending: 8},
			"b.invalid": {latest: 7, pending: 7},
			"c.invalid": {latest: 7, pending: 7},
		}}
		_, err := c.SignSweep(t.Context(), spec, executor, 7, call)
		if err == nil || !strings.Contains(err.Error(), "nonce anomaly") {
			t.Fatalf("expected nonce anomaly refusal, got %v", err)
		}
	})

	t.Run("stops on RPC nonce disagreement instead of taking max", func(t *testing.T) {
		c := NewClient(kit.Config{ExecutorKeyFile: keyFile, RPCBSC: "https://a.invalid,https://b.invalid,https://c.invalid"})
		spec, _ := c.ChainSpec("bsc")
		c.hc.HTTPClient().Transport = &nonceSweepTransport{hosts: map[string]nonceHostCfg{
			"a.invalid": {latest: 7, pending: 7},
			"b.invalid": {latest: 8, pending: 8},
			"c.invalid": {latest: 8, pending: 8},
		}}
		_, err := c.SignSweep(t.Context(), spec, executor, 7, call)
		if err == nil || !strings.Contains(err.Error(), "nonce disagreement") {
			t.Fatalf("expected nonce disagreement refusal, got %v", err)
		}
	})

	t.Run("stops when both RPCs lag behind local recorded nonce", func(t *testing.T) {
		c := NewClient(kit.Config{ExecutorKeyFile: keyFile, RPCBSC: "https://a.invalid,https://b.invalid"})
		spec, _ := c.ChainSpec("bsc")
		c.hc.HTTPClient().Transport = &nonceSweepTransport{hosts: map[string]nonceHostCfg{
			"a.invalid": {latest: 6, pending: 6},
			"b.invalid": {latest: 6, pending: 6},
		}}
		_, err := c.SignSweep(t.Context(), spec, executor, 7, call)
		if err == nil || !strings.Contains(err.Error(), "behind local ledger") {
			t.Fatalf("expected behind local ledger refusal, got %v", err)
		}
	})

	t.Run("skips lagging slot 0 to healthy pair matching minNonce", func(t *testing.T) {
		c := NewClient(kit.Config{ExecutorKeyFile: keyFile, RPCBSC: "https://a.invalid,https://b.invalid,https://c.invalid"})
		spec, _ := c.ChainSpec("bsc")
		c.hc.HTTPClient().Transport = &nonceSweepTransport{hosts: map[string]nonceHostCfg{
			"a.invalid": {latest: 6, pending: 6},
			"b.invalid": {latest: 7, pending: 7},
			"c.invalid": {latest: 7, pending: 7},
		}}
		signed, err := c.SignSweep(t.Context(), spec, executor, 7, call)
		if err != nil || signed.Nonce != 7 || signed.Source != 1 {
			t.Fatalf("expected signed tx from source 1 with nonce 7, got %+v err=%v", signed, err)
		}
	})
}

type inspectFailoverTransport struct {
	failHost     string
	thirdQueried bool
	reg          common.Address
	owner        common.Address
	impl         common.Address
}

func (f *inspectFailoverTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	var q struct {
		ID     int               `json:"id"`
		Method string            `json:"method"`
		Params []json.RawMessage `json:"params"`
	}
	if err := json.NewDecoder(r.Body).Decode(&q); err != nil {
		return nil, err
	}
	if r.URL.Host == "c.invalid" {
		f.thirdQueried = true
	}
	var result any
	switch q.Method {
	case "eth_chainId":
		result = "0x38"
	case "eth_call":
		var arg struct {
			Data  string `json:"data"`
			Input string `json:"input"`
		}
		if len(q.Params) > 0 {
			_ = json.Unmarshal(q.Params[0], &arg)
		}
		hexData := arg.Input
		if hexData == "" {
			hexData = arg.Data
		}
		raw := common.FromHex(hexData)
		if len(raw) < 4 {
			return nil, fmt.Errorf("short call data")
		}
		sel := raw[:4]
		switch {
		case bytes.Equal(sel, contractABI.Methods["registry"].ID):
			result = "0x" + common.Bytes2Hex(common.LeftPadBytes(f.reg.Bytes(), 32))
		case bytes.Equal(sel, contractABI.Methods["owner"].ID),
			bytes.Equal(sel, contractABI.Methods["defaultVault"].ID):
			result = "0x" + common.Bytes2Hex(common.LeftPadBytes(f.owner.Bytes(), 32))
		case bytes.Equal(sel, contractABI.Methods["implementation"].ID):
			result = "0x" + common.Bytes2Hex(common.LeftPadBytes(f.impl.Bytes(), 32))
		case bytes.Equal(sel, contractABI.Methods["paused"].ID):
			result = "0x" + strings.Repeat("0", 64)
		case bytes.Equal(sel, contractABI.Methods["allowedTokens"].ID):
			if r.URL.Host == f.failHost {
				return nil, fmt.Errorf("transient rpc timeout")
			}
			result = "0x" + strings.Repeat("0", 63) + "1"
		default:
			return nil, fmt.Errorf("unexpected selector %x", sel)
		}
	default:
		return nil, fmt.Errorf("unexpected method %s", q.Method)
	}
	payload, err := json.Marshal(map[string]any{"id": q.ID, "jsonrpc": "2.0", "result": result})
	if err != nil {
		return nil, err
	}
	return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(payload)), Header: make(http.Header), Request: r}, nil
}

func TestInspectFailsOverOnAllowedTokensRPCError(t *testing.T) {
	reg := common.HexToAddress("0x1000000000000000000000000000000000000001")
	dep := common.HexToAddress("0x2000000000000000000000000000000000000002")
	impl := common.HexToAddress("0x3000000000000000000000000000000000000003")
	owner := common.HexToAddress("0x4000000000000000000000000000000000000004")

	c := NewClient(kit.Config{
		RPCBSC: "https://a.invalid,https://b.invalid,https://c.invalid",
		Manifest: &kit.DeploymentManifest{
			Chains: map[string]kit.ChainDeployment{
				"bsc": {
					ChainID:                56,
					VaultRegistry:          reg.Hex(),
					ReceiverDeployer:       dep.Hex(),
					ReceiverImplementation: impl.Hex(),
					DefaultVault:           owner.Hex(),
				},
			},
		},
	})
	tr := &inspectFailoverTransport{failHost: "a.invalid", reg: reg, owner: owner, impl: impl}
	c.hc.HTTPClient().Transport = tr
	spec, _ := c.ChainSpec("bsc")

	st := c.Inspect(t.Context(), spec, owner.Hex(), "")
	if st.Error != "" || !st.OwnerMatches || !st.ImplementationMatches || !st.AllTokensWhitelisted || st.Paused {
		t.Fatalf("expected clean failover to healthy pair b+c, got %+v", st)
	}
	if !tr.thirdQueried {
		t.Fatalf("expected Inspect to fail over to third RPC after allowedTokens transport error")
	}
}
