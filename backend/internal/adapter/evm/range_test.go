package evm

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/payhex/payhex/backend/internal/gateway"
	"github.com/payhex/payhex/backend/internal/kit"
)

type localHeads struct{ head, from, to uint64 }

func headerAt(n uint64) *types.Header {
	return &types.Header{Number: new(big.Int).SetUint64(n), Difficulty: new(big.Int)}
}
func (s *localHeads) RoundTrip(r *http.Request) (*http.Response, error) {
	var req struct {
		ID     int
		Method string
		Params []json.RawMessage
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		return nil, err
	}
	var val any
	switch req.Method {
	case "eth_chainId":
		val = "0x38"
	case "eth_getBlockByNumber":
		var arg string
		if err := json.Unmarshal(req.Params[0], &arg); err != nil {
			return nil, err
		}
		n := s.head
		if arg != "latest" {
			num, e := hexutil.DecodeUint64(arg)
			if e != nil {
				return nil, e
			}
			n = num
		}
		val = headerAt(n)
	case "eth_getLogs":
		var rng struct{ FromBlock, ToBlock hexutil.Uint64 }
		if err := json.Unmarshal(req.Params[0], &rng); err != nil {
			return nil, err
		}
		s.from, s.to = uint64(rng.FromBlock), uint64(rng.ToBlock)
		events := []types.Log{}
		for _, n := range []uint64{810, 850} {
			if n < s.from || n > s.to {
				continue
			}
			events = append(events, types.Log{Address: common.HexToAddress(BSCUSDTContractHex), BlockHash: headerAt(n).Hash(), BlockNumber: n, TxHash: common.BigToHash(new(big.Int).SetUint64(n)), Topics: []common.Hash{transferEventID, common.HexToHash("0x42"), common.HexToHash("0x43")}, Data: common.LeftPadBytes(big.NewInt(1000000000000000000).Bytes(), 32)})
		}
		val = events
	default:
		return nil, fmt.Errorf("unexpected method %s", req.Method)
	}
	b, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": val})
	if err != nil {
		return nil, err
	}
	return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(b)), Header: make(http.Header), Request: r}, nil
}

func TestPinnedInitialScanWindow(t *testing.T) {
	c := NewClient(kit.Config{RPCBSC: "https://one.invalid,https://two.invalid"})
	spec, _ := c.ChainSpec("bsc")
	var anchor uint64
	for _, head := range []uint64{1000, 1100} {
		mock := &localHeads{head: head}
		c.hc.HTTPClient().Transport = mock
		got, err := c.Scan(t.Context(), spec, anchor, "", func() ([]string, error) {
			return []string{common.HexToAddress("0x43").Hex()}, nil
		})
		if err != nil {
			t.Fatal(err)
		}
		if got.FromBlock != 786 || mock.from != got.FromBlock || len(got.Transfers) != 2 {
			t.Fatalf("wrong range at head %d: %+v", head, got)
		}
		anchor = got.FromBlock
	}
}

type hostScanConfig struct {
	chainID     string
	head        uint64
	failLatest  bool
	failLogs    bool
	extraBlocks []uint64
	logAmount   int64
}

type multiHostScanTransport struct {
	hosts      map[string]hostScanConfig
	logQueries map[string]int
	events     []string
}

func (m *multiHostScanTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	var req struct {
		ID     int
		Method string
		Params []json.RawMessage
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		return nil, err
	}
	cfg := m.hosts[r.URL.Host]
	var val any
	switch req.Method {
	case "eth_chainId":
		if cfg.chainID != "" {
			val = cfg.chainID
		} else {
			val = "0x38"
		}
	case "eth_getBlockByNumber":
		var arg string
		if err := json.Unmarshal(req.Params[0], &arg); err != nil {
			return nil, err
		}
		if arg == "latest" {
			m.events = append(m.events, "latest:"+r.URL.Host)
			if cfg.failLatest {
				return nil, fmt.Errorf("latest timeout on %s", r.URL.Host)
			}
			val = headerAt(cfg.head)
		} else {
			num, e := hexutil.DecodeUint64(arg)
			if e != nil {
				return nil, e
			}
			val = headerAt(num)
		}
	case "eth_getLogs":
		m.events = append(m.events, "logs:"+r.URL.Host)
		if m.logQueries != nil {
			m.logQueries[r.URL.Host]++
		}
		if cfg.failLogs {
			return nil, fmt.Errorf("logs timeout on %s", r.URL.Host)
		}
		var rng struct{ FromBlock, ToBlock hexutil.Uint64 }
		if err := json.Unmarshal(req.Params[0], &rng); err != nil {
			return nil, err
		}
		amt := cfg.logAmount
		if amt == 0 {
			amt = 1_000_000_000_000_000_000
		}
		events := []types.Log{}
		for _, n := range cfg.extraBlocks {
			if n < uint64(rng.FromBlock) || n > uint64(rng.ToBlock) {
				continue
			}
			events = append(events, types.Log{
				Address:     common.HexToAddress(BSCUSDTContractHex),
				BlockHash:   headerAt(n).Hash(),
				BlockNumber: n,
				TxHash:      common.BigToHash(new(big.Int).SetUint64(n)),
				Topics:      []common.Hash{transferEventID, common.HexToHash("0x42"), common.HexToHash("0x43")},
				Data:        common.LeftPadBytes(big.NewInt(amt).Bytes(), 32),
			})
		}
		val = events
	default:
		return nil, fmt.Errorf("unexpected method %s", req.Method)
	}
	b, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": val})
	if err != nil {
		return nil, err
	}
	return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(b)), Header: make(http.Header), Request: r}, nil
}

func TestScanThreeRPCsSelectionAndOrdering(t *testing.T) {
	watch := func() ([]string, error) { return []string{common.HexToAddress("0x43").Hex()}, nil }

	t.Run("first lagging skips to healthy pair", func(t *testing.T) {
		c := NewClient(kit.Config{RPCBSC: "https://a.invalid,https://b.invalid,https://c.invalid"})
		spec, _ := c.ChainSpec("bsc")
		tr := &multiHostScanTransport{
			logQueries: map[string]int{},
			hosts: map[string]hostScanConfig{
				"a.invalid": {head: 950},
				"b.invalid": {head: 1050},
				"c.invalid": {head: 1050},
			},
		}
		c.hc.HTTPClient().Transport = tr
		got, err := c.Scan(t.Context(), spec, 990, headerAt(990).Hash().Hex(), watch)
		if err != nil {
			t.Fatalf("expected healthy pair b+c to succeed, got %v", err)
		}
		if got.Block != 1036 {
			t.Fatalf("expected end=1036, got %d", got.Block)
		}
		if tr.logQueries["a.invalid"] != 0 || tr.logQueries["b.invalid"] != 1 || tr.logQueries["c.invalid"] != 1 {
			t.Fatalf("lagging node must not read logs: %+v", tr.logQueries)
		}
	})

	t.Run("head failure node never re-enters log read", func(t *testing.T) {
		c := NewClient(kit.Config{RPCBSC: "https://a.invalid,https://b.invalid,https://c.invalid"})
		spec, _ := c.ChainSpec("bsc")
		tr := &multiHostScanTransport{
			logQueries: map[string]int{},
			hosts: map[string]hostScanConfig{
				"a.invalid": {failLatest: true},
				"b.invalid": {head: 1050},
				"c.invalid": {head: 1050},
			},
		}
		c.hc.HTTPClient().Transport = tr
		if _, err := c.Scan(t.Context(), spec, 990, headerAt(990).Hash().Hex(), watch); err != nil {
			t.Fatalf("expected b+c to succeed, got %v", err)
		}
		if tr.logQueries["a.invalid"] != 0 || tr.logQueries["b.invalid"] != 1 || tr.logQueries["c.invalid"] != 1 {
			t.Fatalf("head-failed node re-entered log read: %+v", tr.logQueries)
		}
	})

	t.Run("third rpc cannot mask finalized disagreement", func(t *testing.T) {
		c := NewClient(kit.Config{RPCBSC: "https://a.invalid,https://b.invalid,https://c.invalid"})
		spec, _ := c.ChainSpec("bsc")
		tr := &multiHostScanTransport{
			logQueries: map[string]int{},
			hosts: map[string]hostScanConfig{
				"a.invalid": {head: 1050, extraBlocks: []uint64{1000}, logAmount: 1_000_000_000_000_000_000},
				"b.invalid": {head: 1050, extraBlocks: []uint64{1000}, logAmount: 2_000_000_000_000_000_000},
				"c.invalid": {head: 1050, extraBlocks: []uint64{1000}, logAmount: 1_000_000_000_000_000_000},
			},
		}
		c.hc.HTTPClient().Transport = tr
		_, err := c.Scan(t.Context(), spec, 990, headerAt(990).Hash().Hex(), watch)
		if !errors.Is(err, gateway.ErrRPCDisagreement) {
			t.Fatalf("expected ErrRPCDisagreement, got %v", err)
		}
		if tr.logQueries["c.invalid"] != 0 {
			t.Fatalf("third RPC should not be consulted after confirmed disagreement: %+v", tr.logQueries)
		}
	})

	t.Run("transport failure on log read falls back to third healthy rpc", func(t *testing.T) {
		c := NewClient(kit.Config{RPCBSC: "https://a.invalid,https://b.invalid,https://c.invalid"})
		spec, _ := c.ChainSpec("bsc")
		tr := &multiHostScanTransport{
			logQueries: map[string]int{},
			hosts: map[string]hostScanConfig{
				"a.invalid": {head: 1050, extraBlocks: []uint64{1000}},
				"b.invalid": {head: 1050, failLogs: true},
				"c.invalid": {head: 1050, extraBlocks: []uint64{1000}},
			},
		}
		c.hc.HTTPClient().Transport = tr
		got, err := c.Scan(t.Context(), spec, 990, headerAt(990).Hash().Hex(), watch)
		if err != nil || len(got.Transfers) != 1 {
			t.Fatalf("expected fallback to c.invalid, got transfers=%d err=%v", len(got.Transfers), err)
		}
		if tr.logQueries["c.invalid"] != 1 {
			t.Fatalf("expected fallback query on c.invalid: %+v", tr.logQueries)
		}
	})

	t.Run("fixes scan window before loading watched addresses", func(t *testing.T) {
		c := NewClient(kit.Config{RPCBSC: "https://a.invalid,https://b.invalid"})
		spec, _ := c.ChainSpec("bsc")
		tr := &multiHostScanTransport{
			hosts: map[string]hostScanConfig{
				"a.invalid": {head: 1050},
				"b.invalid": {head: 1050},
			},
		}
		c.hc.HTTPClient().Transport = tr
		_, err := c.Scan(t.Context(), spec, 990, headerAt(990).Hash().Hex(), func() ([]string, error) {
			tr.events = append(tr.events, "load_addresses")
			return []string{common.HexToAddress("0x43").Hex()}, nil
		})
		if err != nil {
			t.Fatal(err)
		}
		want := []string{"latest:a.invalid", "latest:b.invalid", "load_addresses", "logs:a.invalid", "logs:b.invalid"}
		if fmt.Sprint(tr.events) != fmt.Sprint(want) {
			t.Fatalf("wrong event order: got %v want %v", tr.events, want)
		}
	})
}

func TestScanUnconfirmedTipRequiresBothRPCs(t *testing.T) {
	watch := func() ([]string, error) { return []string{common.HexToAddress("0x43").Hex()}, nil }
	for _, rpcs := range []string{"https://a.invalid,https://b.invalid", "https://b.invalid,https://a.invalid"} {
		c := NewClient(kit.Config{RPCBSC: rpcs})
		spec, _ := c.ChainSpec("bsc")
		// head=1050, MinConfirmations=15 => safe/end=1036.
		// Block 1000 is finalized (both), 1045 is tip (both), 1046 is tip (only a.invalid).
		tr := &multiHostScanTransport{
			hosts: map[string]hostScanConfig{
				"a.invalid": {head: 1050, extraBlocks: []uint64{1000, 1045, 1046}},
				"b.invalid": {head: 1050, extraBlocks: []uint64{1000, 1045}},
			},
		}
		c.hc.HTTPClient().Transport = tr
		got, err := c.Scan(t.Context(), spec, 990, headerAt(990).Hash().Hex(), watch)
		if err != nil {
			t.Fatalf("rpcs=%s unexpected err: %v", rpcs, err)
		}
		if len(got.Transfers) != 2 || got.Transfers[0].BlockNumber != 1000 || got.Transfers[1].BlockNumber != 1045 {
			t.Fatalf("rpcs=%s single-source unconfirmed tip leaked: %+v", rpcs, got.Transfers)
		}
	}
}
