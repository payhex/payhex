package evm

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"math/big"
	"os"
	"slices"
	"strings"

	"github.com/payhex/payhex/backend/internal/gateway"
	"github.com/payhex/payhex/backend/internal/kit"
	"github.com/shopspring/decimal"
)

var errUnstable = gateway.ErrRPCUnstable

// Only transport failures may be skipped. Two different observations stop the read.
func readPair[T any](sources []string, read func(string) (T, error), agree func(T, T) bool) (T, error) {
	return comparePair(sources, read, agree, gateway.ErrRPCDisagreement)
}

func comparePair[T any](sources []string, read func(string) (T, error), agree func(T, T) bool, mismatch error) (T, error) {
	var first T
	have := false
	for _, source := range sources {
		v, err := read(source)
		if errors.Is(err, gateway.ErrRPCDisagreement) || errors.Is(err, errUnstable) {
			return first, err
		}
		if err != nil {
			continue
		}
		if !have {
			first = v
			have = true
			continue
		}
		if !agree(first, v) {
			return first, mismatch
		}
		return first, nil
	}
	return first, fmt.Errorf("two independent RPC responses required")
}

func (c *Client) checkChain(ctx context.Context, source string, spec gateway.EVMChainSpec) error {
	ec, raw, err := c.dial(ctx, source)
	if err != nil {
		return err
	}
	defer raw.Close()
	id, err := ec.ChainID(ctx)
	if err != nil {
		return err
	}
	if !id.IsUint64() || id.Uint64() != spec.ChainID {
		return gateway.ErrRPCDisagreement
	}
	return nil
}

func (c *Client) Transfers(ctx context.Context, spec gateway.EVMChainSpec, hash string) ([]gateway.OnChainTransfer, error) {
	var bothConfirmed bool
	var confirmations int64
	res, err := comparePair(c.cfg.RPCURLsForChain(spec.Code), func(u string) (verifiedTransferReceipt, error) {
		if err := c.checkChain(ctx, u, spec); err != nil {
			return verifiedTransferReceipt{}, err
		}
		return c.verifyTransferReceipt(ctx, spec, u, hash)
	}, func(a, b verifiedTransferReceipt) bool {
		minConf := min(a.Confirmations, b.Confirmations)
		bothConfirmed = minConf >= spec.MinConfirmations
		confirmations = minConf
		if a.BlockNumber != b.BlockNumber || !strings.EqualFold(a.BlockHash, b.BlockHash) || a.Success != b.Success {
			return false
		}
		if len(a.Transfers) != len(b.Transfers) {
			return false
		}
		for i := range a.Transfers {
			x, y := a.Transfers[i], b.Transfers[i]
			x.Confirmations = minConf
			y.Confirmations = minConf
			if x != y {
				return false
			}
		}
		return true
	}, errUnstable)
	if bothConfirmed && errors.Is(err, errUnstable) {
		return nil, gateway.ErrRPCDisagreement
	}
	if err != nil {
		return nil, err
	}
	for i := range res.Transfers {
		res.Transfers[i].Confirmations = confirmations
	}
	return res.Transfers, nil
}

func (c *Client) Receipt(ctx context.Context, spec gateway.EVMChainSpec, hash string) (gateway.TxReceiptStatus, error) {
	var confirmations int64
	r, err := readPair(c.cfg.RPCURLsForChain(spec.Code), func(u string) (gateway.TxReceiptStatus, error) {
		if err := c.checkChain(ctx, u, spec); err != nil {
			return gateway.TxReceiptStatus{}, err
		}
		return c.receipt(ctx, spec, u, hash)
	}, func(a, b gateway.TxReceiptStatus) bool {
		confirmations = min(a.Confirmations, b.Confirmations)
		return a.BlockHash == b.BlockHash && a.BlockNumber == b.BlockNumber && a.Success == b.Success && a.Sender == b.Sender && a.Nonce == b.Nonce && a.To == b.To && a.Input == b.Input && a.RawValue == b.RawValue && a.LogCount == b.LogCount && a.LogsHash == b.LogsHash && slices.Equal(a.SweptEvents, b.SweptEvents)
	})
	r.Confirmations = confirmations
	return r, err
}

func splitFinalizedTransfers(rows []gateway.OnChainTransfer, end uint64) (finalized, tip []gateway.OnChainTransfer) {
	for i, tx := range rows {
		if tx.BlockNumber > end {
			return rows[:i], rows[i:]
		}
	}
	return rows, nil
}

func mergeScanResults(a, b gateway.ScanResult, end uint64) (gateway.ScanResult, bool) {
	aFin, aTip := splitFinalizedTransfers(a.Transfers, end)
	bFin, bTip := splitFinalizedTransfers(b.Transfers, end)
	if !strings.EqualFold(a.Hash, b.Hash) || !slices.Equal(aFin, bFin) {
		return gateway.ScanResult{}, false
	}
	merged := make([]gateway.OnChainTransfer, 0, len(aFin)+min(len(aTip), len(bTip)))
	merged = append(merged, aFin...)
	// Only keep unconfirmed tip transfers observed identically by both RPC sources.
	for _, tx := range aTip {
		if slices.Contains(bTip, tx) && (len(merged) == 0 || merged[len(merged)-1] != tx) {
			merged = append(merged, tx)
		}
	}
	return gateway.ScanResult{
		Block:     a.Block,
		Hash:      strings.ToLower(a.Hash),
		Transfers: merged,
	}, true
}

// Scan fixes a common finalized window on two healthy sources, loads watched addresses
// against that fixed upper bound, and requires finalized logs to match across both sources.
// Unconfirmed tip transfers are intersected so a single RPC cannot inject pending rows.
func (c *Client) Scan(ctx context.Context, spec gateway.EVMChainSpec, cursor uint64, hash string, loadAddresses func() ([]string, error)) (gateway.ScanResult, error) {
	sources := c.cfg.RPCURLsForChain(spec.Code)
	if spec.MinConfirmations < 1 {
		return gateway.ScanResult{}, fmt.Errorf("invalid min confirmations")
	}
	policy := c.byCode[spec.Code]
	if policy.MaxBlocksPerTick == 0 {
		return gateway.ScanResult{}, fmt.Errorf("unsupported network")
	}

	type headSample struct {
		url  string
		head uint64
	}
	var qualified []headSample
	var remaining []string
	sawBehind := false
	for i, u := range sources {
		if err := c.checkChain(ctx, u, spec); err != nil {
			if errors.Is(err, gateway.ErrRPCDisagreement) {
				return gateway.ScanResult{}, err
			}
			continue
		}
		h, _, err := c.LatestBlock(ctx, u)
		if err != nil {
			continue
		}
		if h < uint64(spec.MinConfirmations) || h-uint64(spec.MinConfirmations)+1 < cursor {
			sawBehind = true
			continue
		}
		qualified = append(qualified, headSample{url: u, head: h})
		if len(qualified) == 2 {
			remaining = sources[i+1:]
			break
		}
	}
	if len(qualified) < 2 {
		if sawBehind {
			return gateway.ScanResult{}, fmt.Errorf("head behind scan cursor")
		}
		return gateway.ScanResult{}, fmt.Errorf("two independent RPC responses required")
	}

	head := min(qualified[0].head, qualified[1].head)
	safe := head - uint64(spec.MinConfirmations) + 1
	base, overlap := cursor, policy.ScanOverlapBlocks
	if cursor == 0 {
		base, overlap = safe, policy.InitialLookbackBlocks
	} else if hash == "" {
		overlap = 0
	}
	from := uint64(1)
	if base > overlap {
		from = base - overlap
	}
	tip := min(head, from+policy.MaxBlocksPerTick-1)
	end := min(safe, tip)
	if end < cursor {
		return gateway.ScanResult{}, fmt.Errorf("invalid scan window")
	}

	var addresses []string
	if loadAddresses != nil {
		var err error
		addresses, err = loadAddresses()
		if err != nil {
			return gateway.ScanResult{FromBlock: from}, err
		}
	}

	readOne := func(u string, checkHead bool) (gateway.ScanResult, error) {
		var out gateway.ScanResult
		if checkHead {
			if err := c.checkChain(ctx, u, spec); err != nil {
				return out, err
			}
			h, _, err := c.LatestBlock(ctx, u)
			if err != nil {
				return out, err
			}
			if h < tip || h < uint64(spec.MinConfirmations) || h-uint64(spec.MinConfirmations)+1 < end {
				return out, fmt.Errorf("fallback rpc behind scan window")
			}
		}
		if hash != "" {
			prior, err := c.BlockHashByNumber(ctx, u, cursor)
			if err != nil {
				return out, err
			}
			if !strings.EqualFold(prior, hash) {
				return out, fmt.Errorf("%w: CHAIN_REORG at block %d", gateway.ErrRPCDisagreement, cursor)
			}
		}
		rows, err := c.ScanTransfers(ctx, spec, u, from, tip, head, addresses)
		if err != nil {
			return out, err
		}
		// Provider and address chunks may arrive in different orders.
		slices.SortFunc(rows, func(a, b gateway.OnChainTransfer) int {
			return cmp.Or(
				cmp.Compare(a.BlockNumber, b.BlockNumber),
				cmp.Compare(a.LogIndex, b.LogIndex),
				cmp.Compare(a.BlockHash, b.BlockHash),
				cmp.Compare(a.TxHash, b.TxHash),
			)
		})
		out.Block = end
		out.Hash, err = c.BlockHashByNumber(ctx, u, end)
		if err != nil {
			return out, err
		}
		for i, row := range rows {
			if row.BlockNumber < from || row.BlockNumber > tip {
				return out, gateway.ErrRPCDisagreement
			}
			if i > 0 && rows[i-1].BlockNumber == row.BlockNumber && rows[i-1].LogIndex == row.LogIndex && rows[i-1] != row {
				return out, gateway.ErrRPCDisagreement
			}
		}
		out.Transfers = rows
		return out, nil
	}

	type sourceCand struct {
		url       string
		checkHead bool
	}
	candidates := make([]sourceCand, 0, 2+len(remaining))
	candidates = append(candidates,
		sourceCand{url: qualified[0].url, checkHead: false},
		sourceCand{url: qualified[1].url, checkHead: false},
	)
	for _, u := range remaining {
		candidates = append(candidates, sourceCand{url: u, checkHead: true})
	}

	var first gateway.ScanResult
	haveFirst := false
	for _, cand := range candidates {
		res, err := readOne(cand.url, cand.checkHead)
		if errors.Is(err, gateway.ErrRPCDisagreement) || errors.Is(err, errUnstable) {
			return gateway.ScanResult{FromBlock: from}, err
		}
		if err != nil {
			continue
		}
		if !haveFirst {
			first = res
			haveFirst = true
			continue
		}
		merged, ok := mergeScanResults(first, res, end)
		if !ok {
			return gateway.ScanResult{FromBlock: from}, gateway.ErrRPCDisagreement
		}
		merged.FromBlock = from
		return merged, nil
	}
	return gateway.ScanResult{FromBlock: from}, fmt.Errorf("two independent RPC responses required")
}

func (c *Client) Vault(ctx context.Context, code, appHash, token string) (string, error) {
	dep, _ := c.cfg.DeploymentForChain(code)
	spec, _ := c.ChainSpec(code)
	return comparePair(c.cfg.RPCURLsForChain(code), func(u string) (string, error) {
		if err := c.checkChain(ctx, u, spec); err != nil {
			return "", err
		}
		return c.ResolveVault(ctx, u, dep.VaultRegistry, appHash, token)
	}, strings.EqualFold, errUnstable)
}

func (c *Client) Balance(ctx context.Context, code, token, holder string) (string, error) {
	spec, _ := c.ChainSpec(code)
	return comparePair(c.cfg.RPCURLsForChain(code), func(u string) (string, error) {
		if err := c.checkChain(ctx, u, spec); err != nil {
			return "", err
		}
		return c.TokenBalanceRaw(ctx, u, token, holder)
	}, strings.EqualFold, errUnstable)
}

func (c *Client) GasBalance(ctx context.Context, code, executor string) (string, error) {
	for _, u := range c.cfg.RPCURLsForChain(code) {
		if v, err := c.NativeBalanceWei(ctx, u, executor); err == nil {
			return v, nil
		}
	}
	return "", fmt.Errorf("gas balance unavailable on %s", code)
}

func (c *Client) Inspect(ctx context.Context, spec gateway.EVMChainSpec, owner, executor string) gateway.ChainContractStatus {
	dep, _ := c.cfg.DeploymentForChain(spec.Code)
	view, err := comparePair(c.cfg.RPCURLsForChain(spec.Code), func(u string) (gateway.ChainContractStatus, error) {
		v := c.InspectChainContract(ctx, spec, u, dep.VaultRegistry, dep.ReceiverDeployer, dep.ReceiverImplementation, owner, executor)
		if v.Error == gateway.ErrRPCDisagreement.Error() {
			return v, gateway.ErrRPCDisagreement
		}
		if v.Error != "" {
			return v, errors.New(v.Error)
		}
		return v, nil
	}, func(a, b gateway.ChainContractStatus) bool {
		return a.OnChainOwner == b.OnChainOwner && a.OnChainDefaultVault == b.OnChainDefaultVault && a.ImplementationMatches == b.ImplementationMatches && a.Paused == b.Paused && a.ExecutorAuthorized == b.ExecutorAuthorized && slices.Equal(a.Tokens, b.Tokens)
	}, errUnstable)
	if err != nil {
		if view.ChainCode == "" {
			view = c.InspectChainContract(ctx, spec, "", dep.VaultRegistry, dep.ReceiverDeployer, dep.ReceiverImplementation, owner, executor)
		}
		view.Error = err.Error()
	}
	return view
}

func (c *Client) ExecutorAddress() (string, error) {
	if c.cfg.ExecutorKeyFile == "" {
		return "", nil
	}
	key, err := os.ReadFile(c.cfg.ExecutorKeyFile)
	if err != nil {
		return "", err
	}
	addr, err := c.AddressFromPrivKey(strings.TrimSpace(string(key)))
	if err != nil {
		return "", err
	}
	return kit.EIP55Checksum(addr), nil
}

func (c *Client) SignSweep(ctx context.Context, spec gateway.EVMChainSpec, executor string, minNonce uint64, call gateway.BatchSweepCall) (gateway.SignedSweepTx, error) {
	var zero gateway.SignedSweepTx
	key, err := os.ReadFile(c.cfg.ExecutorKeyFile)
	if err != nil {
		return zero, err
	}
	secret := strings.TrimSpace(string(key))
	addr, err := c.AddressFromPrivKey(secret)
	if err != nil || !strings.EqualFold(addr, executor) {
		return zero, fmt.Errorf("executor key mismatch")
	}

	// Verify dedicated executor nonce across two independent healthy RPCs.
	// Never blindly take max(PendingNonceAt): any pending != latest (untracked mempool tx),
	// nonce below locally recorded batches, or RPC disagreement stops signing for manual review.
	type nonceObs struct {
		idx     int
		url     string
		latest  uint64
		pending uint64
	}
	sources := c.cfg.RPCURLsForChain(spec.Code)
	var first nonceObs
	haveFirst := false
	var agreed []nonceObs
	sawBehindLocal := false
	for i, u := range sources {
		if err := c.checkChain(ctx, u, spec); err != nil {
			if errors.Is(err, gateway.ErrRPCDisagreement) {
				return zero, err
			}
			continue
		}
		latest, pending, err := c.executorNonces(ctx, u, executor)
		if err != nil {
			continue
		}
		if pending != latest {
			return zero, fmt.Errorf("executor nonce anomaly on %s: pending=%d latest=%d; inspect mempool before resuming auto-sweep", spec.Code, pending, latest)
		}
		if latest < minNonce {
			sawBehindLocal = true
			continue
		}
		obs := nonceObs{idx: i, url: u, latest: latest, pending: pending}
		if !haveFirst {
			first = obs
			haveFirst = true
			continue
		}
		if first.latest != obs.latest {
			return zero, fmt.Errorf("executor nonce disagreement on %s: rpcs report %d vs %d; wait or inspect executor", spec.Code, first.latest, obs.latest)
		}
		agreed = []nonceObs{first, obs}
		break
	}
	if len(agreed) < 2 {
		if sawBehindLocal {
			return zero, fmt.Errorf("executor nonce on %s is behind local ledger history (expected >= %d)", spec.Code, minNonce)
		}
		return zero, fmt.Errorf("two independent RPC nonce observations required on %s", spec.Code)
	}
	verifiedNonce := agreed[0].latest

	for _, obs := range agreed {
		gas, price, err := c.EstimateBatchSweep(ctx, obs.url, executor, call)
		if err != nil {
			continue
		}
		fee, ok := new(big.Int).SetString(price, 10)
		ceiling, valid := new(big.Int).SetString(c.byCode[spec.Code].MaxSweepFeeWei, 10)
		if !ok || !valid || gas == 0 || gas > 5_000_000 || fee.Sign() <= 0 || fee.Mul(fee, new(big.Int).SetUint64(gas)).Cmp(ceiling) > 0 {
			return zero, fmt.Errorf("unsafe sweep gas estimate")
		}
		signed, err := c.PrepareBatchSweep(ctx, spec, obs.url, secret, call, verifiedNonce, gas, price)
		signed.Source = obs.idx
		return signed, err
	}
	return zero, fmt.Errorf("cannot estimate sweep on %s", spec.Code)
}

func (c *Client) Broadcast(ctx context.Context, code string, signed gateway.SignedSweepTx) error {
	sources := c.cfg.RPCURLsForChain(code)
	if signed.Source < 0 || signed.Source >= len(sources) {
		return fmt.Errorf("missing broadcast source")
	}
	hash, err := c.SendRawTransaction(ctx, sources[signed.Source], signed.RawTxHex)
	if err != nil || !strings.EqualFold(hash, signed.TxHash) {
		return fmt.Errorf("broadcast unconfirmed, check %s", signed.TxHash)
	}
	return nil
}

func (c *Client) GasStatus(code, wei string) (string, string, bool) {
	balance, err := decimal.NewFromString(wei)
	threshold, configErr := decimal.NewFromString(c.byCode[code].LowGasWarnWei)
	if err != nil || configErr != nil {
		return "", "", true
	}
	return balance.Shift(-18).Truncate(4).StringFixed(4), threshold.Shift(-18).StringFixed(4), balance.LessThan(threshold)
}
