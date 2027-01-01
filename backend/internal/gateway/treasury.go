package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"math/big"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/payhex/payhex/backend/internal/kit"
	"github.com/payhex/payhex/backend/internal/store"
)

const (
	maxSaltsPerBatch   = 32
	sweepCheckBudget   = 160
	pendingStaleWindow = 5 * time.Minute
)

func (s *Service) SweepSummary(ctx context.Context, appID string) (SweepSummaryView, error) {
	appID = strings.TrimSpace(appID)
	rows, err := s.store.Read(ctx).SummarizeSweepableGroups(ctx, 0)
	if err != nil {
		return SweepSummaryView{}, err
	}
	groups := make([]SweepSummaryGroup, 0, len(rows))
	for _, r := range rows {
		if appID != "" && r.AppID != appID {
			continue
		}
		groups = append(groups, SweepSummaryGroup{
			IncludesRecovery: r.IncludesRecovery != 0,
			AppID:            r.AppID,
			AppHashHex:       r.AppHashHex,
			ChainCode:        r.ChainCode,
			TokenSymbol:      r.TokenSymbol,
			TokenContract:    r.TokenContract,
			TransferCount:    r.TransferCount,
			ReceiverCount:    r.ReceiverCount,
			TotalMicroUSD:    r.TotalMicroUsd,
			TotalUSD:         kit.FormatMicroUSD(r.TotalMicroUsd),
			OldestCreatedAt:  r.OldestCreatedAt,
		})
	}
	quar, err := s.store.Read(ctx).SumQuarantinedUnsweptMicroUSD(ctx, appID)
	if err != nil {
		return SweepSummaryView{}, err
	}
	execAddr := s.cfg.ExecutorAddress
	return SweepSummaryView{
		Groups:                  groups,
		QuarantinedUnsweptMicro: quar,
		QuarantinedUnsweptUSD:   kit.FormatMicroUSD(quar),
		AutoSweepConfigured:     execAddr != "",
		ExecutorAddress:         execAddr,
	}, nil
}

type cleanSelection struct {
	appID          string
	appHash        string
	tokenSymbol    string
	tokenContract  string
	salts, amounts []string
	call           BatchSweepCall
	transfers      []store.VSweepableCleanTransfer
	totalMicroUSD  int64
	next           string
	skipped        []BalanceMismatch
	recovery       bool
}

type autoSweepCursor struct {
	AfterMicro    int64    `json:"after_micro,omitempty"`
	AfterReceiver string   `json:"after_receiver,omitempty"`
	Carried       []string `json:"carried,omitempty"`
}

func parseAutoSweepCursor(raw string) autoSweepCursor {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return autoSweepCursor{}
	}
	var c autoSweepCursor
	if err := json.Unmarshal([]byte(raw), &c); err != nil {
		return autoSweepCursor{}
	}
	if len(c.Carried) >= maxSaltsPerBatch {
		c.Carried = c.Carried[:maxSaltsPerBatch-1]
	}
	return c
}

func encodeAutoSweepCursor(c autoSweepCursor) string {
	if c.AfterReceiver == "" && len(c.Carried) == 0 {
		return ""
	}
	b, err := json.Marshal(c)
	if err != nil {
		return ""
	}
	return string(b)
}

func popReceiverGroup(rows []store.VSweepableCleanTransfer) ([]store.VSweepableCleanTransfer, []store.VSweepableCleanTransfer) {
	if len(rows) == 0 {
		return nil, nil
	}
	rid := rows[0].ReceiverID
	i := 1
	for i < len(rows) && rows[i].ReceiverID == rid {
		i++
	}
	return rows[:i], rows[i:]
}

func sumReceiverGroup(group []store.VSweepableCleanTransfer, runningTotal int64) (*big.Int, int64, error) {
	sum := new(big.Int)
	var subtotal int64
	for _, item := range group {
		amount, valid := new(big.Int).SetString(item.RawAmount, 10)
		if !valid || amount.Sign() <= 0 || item.AmountMicroUsd > math.MaxInt64-runningTotal-subtotal {
			return nil, 0, fmt.Errorf("invalid transfer amount")
		}
		sum.Add(sum, amount)
		subtotal += item.AmountMicroUsd
	}
	return sum, subtotal, nil
}

func balanceMismatchError(skipped []BalanceMismatch, next string) *kit.AppError {
	msg := "No receiver balances match the ledger"
	if len(skipped) > 0 {
		first := skipped[0]
		msg += fmt.Sprintf(" (%d skipped, %s expected %s raw, observed %s)", len(skipped), first.Address, first.Expected, first.Observed)
	}
	if next != "" {
		msg += ". Resume with --after " + next
	}
	ae := kit.Conflict("balance_mismatch", msg)
	ae.Details = append(ae.Details, kit.ErrorDetail{
		Location: "code",
		Message:  "balance_mismatch",
		Value:    "balance_mismatch",
	})
	if next != "" {
		ae.Details = append(ae.Details, kit.ErrorDetail{
			Location: "next_receiver",
			Message:  "Resume after this receiver",
			Value:    next,
		})
	}
	if len(skipped) > 0 {
		ae.Details = append(ae.Details, kit.ErrorDetail{
			Location: "skipped_count",
			Message:  "Receivers skipped due to balance mismatch",
			Value:    strconv.Itoa(len(skipped)),
		})
	}
	return ae
}

func (s *Service) sweepDeployment(ctx context.Context, code string, manual bool) (kit.ChainDeployment, error) {
	settings, err := s.GetSettings(ctx)
	if err != nil {
		return kit.ChainDeployment{}, err
	}
	if settings.MaintenanceFreeze {
		return kit.ChainDeployment{}, kit.Conflict("maintenance_freeze", "Payments paused")
	}
	chain, err := s.store.Read(ctx).GetEVMChain(ctx, code)
	if err != nil {
		return kit.ChainDeployment{}, err
	}
	dep, ok := s.cfg.DeploymentForChain(code)
	if !ok || s.evm == nil || s.cfg.DevMode || !s.scanHealthy(chain) || (!manual && chain.Enabled == 0) || len(s.cfg.RPCURLsForChain(code)) < 2 {
		return kit.ChainDeployment{}, kit.Conflict("chain_unavailable", "Chain unavailable for sweeping")
	}
	return dep, nil
}

func (s *Service) planManualSweep(ctx context.Context, appID, code, token, after string) (cleanSelection, error) {
	var sel cleanSelection
	dep, err := s.sweepDeployment(ctx, code, true)
	if err != nil {
		return sel, err
	}
	query := store.ListSweepableCleanTransfersParams{
		ChainCode:     code,
		AppID:         strings.TrimSpace(appID),
		TokenSymbol:   strings.ToUpper(strings.TrimSpace(token)),
		AfterReceiver: after,
	}
	q := s.store.Read(ctx)
	rows, err := q.ListSweepableCleanTransfers(ctx, query)
	if err != nil {
		return sel, err
	}
	if len(rows) == 0 {
		return sel, kit.NotFound("No eligible transfers")
	}
	first := rows[0]
	query.AppID, query.TokenSymbol = first.AppID, first.TokenSymbol
	sel = cleanSelection{appID: first.AppID, appHash: first.AppHashHex, tokenContract: first.TokenContract, tokenSymbol: first.TokenSymbol}
	vault, err := s.evm.Vault(ctx, code, sel.appHash, sel.tokenContract)
	if err != nil {
		return sel, readRPCError(err)
	}
	if _, ok := kit.NormalizeAddress(vault); !ok {
		return sel, fmt.Errorf("invalid vault")
	}
	// Read 32 receivers plus a 1-receiver lookahead per page, bounded at 160 checks.
	stop := time.Now().Add(20 * time.Second)
	pagePopped := 0
	for checked := 0; len(rows) > 0; checked++ {
		if len(sel.salts) == maxSaltsPerBatch || checked >= sweepCheckBudget || time.Now().After(stop) {
			break
		}
		if pagePopped == maxSaltsPerBatch {
			query.AfterReceiver = sel.next
			rows, err = q.ListSweepableCleanTransfers(ctx, query)
			if err != nil {
				return sel, err
			}
			if len(rows) == 0 {
				break
			}
			pagePopped = 0
		}
		var group []store.VSweepableCleanTransfer
		group, rows = popReceiverGroup(rows)
		pagePopped++
		r := group[0]
		sum, subtotal, err := sumReceiverGroup(group, sel.totalMicroUSD)
		if err != nil {
			return sel, err
		}
		balance, err := s.evm.Balance(ctx, code, sel.tokenContract, r.ReceiverAddress)
		if err != nil {
			return sel, readRPCError(err)
		}
		sel.next = r.ReceiverID
		if balance != sum.String() {
			sel.skipped = append(sel.skipped, BalanceMismatch{Address: r.ReceiverAddress, Expected: sum.String(), Observed: balance})
			continue
		}
		sel.recovery = sel.recovery || r.ManualOnly != 0
		sel.transfers = append(sel.transfers, group...)
		sel.totalMicroUSD += subtotal
		sel.salts = append(sel.salts, r.SaltHex)
		sel.amounts = append(sel.amounts, balance)
	}
	if len(rows) == 0 {
		sel.next = ""
	}
	if len(sel.salts) == 0 {
		return sel, balanceMismatchError(sel.skipped, sel.next)
	}
	sel.call, err = s.evm.EncodeBatchSweep(dep.ReceiverDeployer, sel.appHash, sel.tokenContract, vault, sel.salts, sel.amounts)
	return sel, err
}

// planAutoSweep selects up to 32 highest-value receivers (excluding pure zero-micro-USD dust)
// within a 160-balance-check budget. Carried receiver IDs from a split-budget tick are always
// re-verified live from SQLite and dual-RPC Balance before inclusion.
func (s *Service) planAutoSweep(ctx context.Context, appID, code, token string, cursor autoSweepCursor, threshold int64) (cleanSelection, autoSweepCursor, error) {
	var sel cleanSelection
	dep, err := s.sweepDeployment(ctx, code, false)
	if err != nil {
		return sel, cursor, err
	}

	q := s.store.Read(ctx)
	appID = strings.TrimSpace(appID)
	token = strings.ToUpper(strings.TrimSpace(token))

	var carriedRows []store.VSweepableCleanTransfer
	if len(cursor.Carried) > 0 {
		carriedRows, err = q.ListAutoSweepableTransfersByReceivers(ctx, store.ListAutoSweepableTransfersByReceiversParams{
			ChainCode:   code,
			AppID:       appID,
			TokenSymbol: token,
			ReceiverIds: cursor.Carried,
		})
		if err != nil {
			return sel, cursor, err
		}
	}
	pageRows, err := q.ListAutoSweepableCleanTransfers(ctx, store.ListAutoSweepableCleanTransfersParams{
		ChainCode:     code,
		AppID:         appID,
		TokenSymbol:   token,
		AfterReceiver: cursor.AfterReceiver,
		AfterMicroUsd: cursor.AfterMicro,
	})
	if err != nil {
		return sel, cursor, err
	}
	if len(carriedRows) == 0 && len(pageRows) == 0 {
		if cursor.AfterReceiver != "" || len(cursor.Carried) > 0 {
			return sel, autoSweepCursor{}, nil
		}
		return sel, autoSweepCursor{}, kit.NotFound("No eligible transfers")
	}

	var first store.VSweepableCleanTransfer
	if len(carriedRows) > 0 {
		first = carriedRows[0]
	} else {
		first = pageRows[0]
	}
	sel = cleanSelection{
		appID:         first.AppID,
		appHash:       first.AppHashHex,
		tokenContract: first.TokenContract,
		tokenSymbol:   first.TokenSymbol,
	}
	vault, err := s.evm.Vault(ctx, code, sel.appHash, sel.tokenContract)
	if err != nil {
		return sel, cursor, s.rpcError(ctx, code, err)
	}
	if _, ok := kit.NormalizeAddress(vault); !ok {
		return sel, cursor, fmt.Errorf("invalid vault")
	}

	stop := time.Now().Add(20 * time.Second)
	checked := 0
	seen := make(map[string]bool, len(cursor.Carried))
	selectedIDs := make([]string, 0, maxSaltsPerBatch)

	verifyGroup := func(group []store.VSweepableCleanTransfer) (int64, error) {
		r := group[0]
		sum, subtotal, err := sumReceiverGroup(group, sel.totalMicroUSD)
		if err != nil {
			return 0, err
		}
		balance, err := s.evm.Balance(ctx, code, sel.tokenContract, r.ReceiverAddress)
		if err != nil {
			return 0, s.rpcError(ctx, code, err)
		}
		if balance != sum.String() {
			sel.skipped = append(sel.skipped, BalanceMismatch{Address: r.ReceiverAddress, Expected: sum.String(), Observed: balance})
			return subtotal, nil
		}
		sel.transfers = append(sel.transfers, group...)
		sel.totalMicroUSD += subtotal
		sel.salts = append(sel.salts, r.SaltHex)
		sel.amounts = append(sel.amounts, balance)
		selectedIDs = append(selectedIDs, r.ReceiverID)
		return subtotal, nil
	}

	// Phase A: live re-verification of carried receivers from a prior split-budget pass.
	for len(carriedRows) > 0 {
		if len(sel.salts) == maxSaltsPerBatch || checked >= sweepCheckBudget || time.Now().After(stop) {
			break
		}
		var group []store.VSweepableCleanTransfer
		group, carriedRows = popReceiverGroup(carriedRows)
		seen[group[0].ReceiverID] = true
		checked++
		if _, err := verifyGroup(group); err != nil {
			return sel, cursor, err
		}
	}

	// Phase B: continue scanning by (receiver_micro_usd DESC, receiver_id ASC).
	lastMicro := cursor.AfterMicro
	lastReceiver := cursor.AfterReceiver
	pagePopped := 0
	for len(pageRows) > 0 {
		if len(sel.salts) == maxSaltsPerBatch || checked >= sweepCheckBudget || time.Now().After(stop) {
			break
		}
		if pagePopped == maxSaltsPerBatch {
			pageRows, err = q.ListAutoSweepableCleanTransfers(ctx, store.ListAutoSweepableCleanTransfersParams{
				ChainCode:     code,
				AppID:         appID,
				TokenSymbol:   token,
				AfterReceiver: lastReceiver,
				AfterMicroUsd: lastMicro,
			})
			if err != nil {
				return sel, cursor, err
			}
			if len(pageRows) == 0 {
				break
			}
			pagePopped = 0
		}
		var group []store.VSweepableCleanTransfer
		group, pageRows = popReceiverGroup(pageRows)
		pagePopped++
		r := group[0]
		_, subtotal, err := sumReceiverGroup(group, sel.totalMicroUSD)
		if err != nil {
			return sel, cursor, err
		}
		lastMicro = subtotal
		lastReceiver = r.ReceiverID
		if seen[r.ReceiverID] {
			continue
		}
		seen[r.ReceiverID] = true
		checked++
		if _, err := verifyGroup(group); err != nil {
			return sel, cursor, err
		}
	}

	reachedEnd := len(pageRows) == 0
	var nextCursor autoSweepCursor
	if len(sel.salts) == 0 {
		if !reachedEnd && lastReceiver != "" {
			nextCursor = autoSweepCursor{AfterMicro: lastMicro, AfterReceiver: lastReceiver}
		}
		return sel, nextCursor, balanceMismatchError(sel.skipped, nextCursor.AfterReceiver)
	}
	if sel.totalMicroUSD <= 0 || sel.totalMicroUSD < threshold {
		// Since candidates are ordered by value DESC, if 32 receivers still fall short of threshold
		// or we reached the end of the list, reset the cursor cleanly; otherwise carry verified IDs
		// across the budget boundary for live re-verification on the next tick.
		if !reachedEnd && len(sel.salts) < maxSaltsPerBatch && lastReceiver != "" {
			nextCursor = autoSweepCursor{
				AfterMicro:    lastMicro,
				AfterReceiver: lastReceiver,
				Carried:       selectedIDs,
			}
		}
		return sel, nextCursor, nil
	}
	if !reachedEnd && lastReceiver != "" {
		nextCursor = autoSweepCursor{AfterMicro: lastMicro, AfterReceiver: lastReceiver}
	}
	sel.call, err = s.evm.EncodeBatchSweep(dep.ReceiverDeployer, sel.appHash, sel.tokenContract, vault, sel.salts, sel.amounts)
	return sel, nextCursor, err
}

func (s *Service) ExportOfflineBatch(ctx context.Context, appID, chainCode, tokenSymbol, after string) (OfflineBatchPlan, error) {
	code := strings.ToLower(strings.TrimSpace(chainCode))
	sel, err := s.planManualSweep(ctx, appID, code, tokenSymbol, after)
	if err != nil {
		return OfflineBatchPlan{}, err
	}
	spec, _ := s.evm.ChainSpec(code)
	chainID, call, vault := spec.ChainID, sel.call, sel.call.ExpectedVault
	vaultChecksum := kit.EIP55Checksum(vault)
	safeBatch := s.evm.SafeSweepBatch(chainID, call,
		fmt.Sprintf("PayHex Sweep (%s %s · $%s)", strings.ToUpper(code), sel.tokenSymbol, kit.FormatMicroUSD(sel.totalMicroUSD)),
		fmt.Sprintf("app=%s vault=%s receivers=%d transfers=%d includes_treasury_only=%t", sel.appID, vaultChecksum, len(sel.salts), len(sel.transfers), sel.recovery))
	return OfflineBatchPlan{
		Skipped: sel.skipped, NextReceiver: sel.next, IncludesRecovery: sel.recovery,
		AppID:         sel.appID,
		ChainCode:     code,
		ChainID:       chainID,
		TokenSymbol:   sel.tokenSymbol,
		TokenContract: sel.tokenContract,
		VaultAddress:  vaultChecksum,
		ReceiverCount: len(sel.salts),
		TransferCount: len(sel.transfers),
		TotalMicroUSD: sel.totalMicroUSD,
		TotalUSD:      kit.FormatMicroUSD(sel.totalMicroUSD),
		Call:          call,
		SafeTxBuilder: safeBatch,
	}, nil
}

func toSweepBatchView(b store.SweepBatch) SweepBatchView {
	needsAttention := false
	if b.Status == SweepStatusPending {
		if createdAt, err := time.Parse(time.RFC3339, b.CreatedAt); err == nil && time.Since(createdAt) >= pendingStaleWindow {
			needsAttention = true
		}
	}
	return SweepBatchView{
		OriginalTxHash: b.OriginalTxHash, BlockNumber: b.BlockNumber, BlockHash: b.BlockHash, VoidReason: b.VoidReason,
		ID:             b.ID,
		AppID:          b.AppID,
		ChainCode:      b.ChainCode,
		TokenSymbol:    b.TokenSymbol,
		TokenContract:  b.TokenContract,
		VaultAddress:   kit.EIP55Checksum(b.VaultAddress),
		Mode:           b.Mode,
		TxHash:         b.TxHash,
		Nonce:          b.Nonce,
		TotalMicroUSD:  b.TotalMicroUsd,
		TotalUSD:       kit.FormatMicroUSD(b.TotalMicroUsd),
		ItemCount:      b.ItemCount,
		Status:         b.Status,
		NeedsAttention: needsAttention,
		ErrorSummary:   b.ErrorSummary,
		CreatedAt:      b.CreatedAt,
		UpdatedAt:      b.UpdatedAt,
	}
}

func (s *Service) AdminSweepBatch(ctx context.Context, appID, id string) (SweepBatchView, error) {
	appID = strings.TrimSpace(appID)
	id = strings.TrimSpace(id)
	row, err := s.store.Read(ctx).GetSweepBatchByID(ctx, id)
	if store.IsNotFound(err) || (err == nil && appID != "" && row.AppID != appID) {
		return SweepBatchView{}, kit.NotFound("Sweep batch not found")
	}
	if err != nil {
		return SweepBatchView{}, err
	}
	return toSweepBatchView(row), nil
}

func (s *Service) ListSweepBatches(ctx context.Context, appID string, chainCode, status string, limit int) ([]SweepBatchView, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	status = strings.ToLower(strings.TrimSpace(status))
	var staleBefore string
	if status == "needs_attention" {
		staleBefore = time.Now().UTC().Add(-pendingStaleWindow).Format(time.RFC3339)
		status = SweepStatusPending
	}
	rows, err := s.store.Read(ctx).ListSweepBatches(ctx, store.ListSweepBatchesParams{
		StaleBefore: staleBefore,
		AppID:       strings.TrimSpace(appID),
		ChainCode:   strings.ToLower(strings.TrimSpace(chainCode)),
		Status:      status,
		LimitN:      int64(limit),
	})
	if err != nil {
		return nil, err
	}
	out := make([]SweepBatchView, 0, len(rows))
	for _, r := range rows {
		out = append(out, toSweepBatchView(r))
	}
	return out, nil
}

// The ledger worker is the only automatic signer. A persisted batch is never rebroadcast.
func (s *Service) RunAutoSweepTick(ctx context.Context) error {
	if s.cfg.DevMode || s.cfg.ExecutorAddress == "" || s.evm == nil {
		return nil
	}
	settings, err := s.GetSettings(ctx)
	if err != nil || !settings.AutoSweepEnabled || settings.MaintenanceFreeze {
		return err
	}
	groups, err := s.store.Read(ctx).SummarizeSweepableGroups(ctx, 1)
	if err != nil {
		return err
	}
	var failures []error
	for _, g := range groups {
		if g.TotalMicroUsd <= 0 || g.TotalMicroUsd < settings.SweepThresholdMicroUSD {
			continue
		}
		count, err := s.store.Read(ctx).CountPendingSweepBatchesByChain(ctx, g.ChainCode)
		if err != nil {
			return err
		}
		if count > 0 {
			continue
		}
		if err := s.executeSweep(ctx, g, settings.SweepThresholdMicroUSD); err != nil {
			failures = append(failures, fmt.Errorf("%s: %w", g.ChainCode, err))
		}
	}
	return errors.Join(failures...)
}

func (s *Service) executeSweep(ctx context.Context, g store.SummarizeSweepableGroupsRow, threshold int64) error {
	chain, err := s.store.Read(ctx).GetEVMChain(ctx, g.ChainCode)
	if err != nil {
		return err
	}
	if !s.payable(chain) {
		return nil
	}
	key := "sweep_cursor:" + g.AppID + ":" + g.ChainCode + ":" + g.TokenSymbol
	rawCursor, err := s.store.Read(ctx).GetSystemSetting(ctx, key)
	if err != nil && !store.IsNotFound(err) {
		return err
	}
	cursor := parseAutoSweepCursor(rawCursor)
	sel, nextCursor, err := s.planAutoSweep(ctx, g.AppID, g.ChainCode, g.TokenSymbol, cursor, threshold)
	nextEncoded := encodeAutoSweepCursor(nextCursor)
	if err != nil {
		// Only advance cursor on deterministic balance_mismatch (never on RPC/transport failures).
		if ae, ok := kit.AsAppError(err); ok && ae.Code == "balance_mismatch" && nextEncoded != rawCursor {
			if saveErr := s.store.SetSetting(ctx, key, nextEncoded); saveErr != nil {
				return saveErr
			}
		}
		return err
	}
	if sel.totalMicroUSD <= 0 || sel.totalMicroUSD < threshold {
		if nextEncoded != rawCursor {
			if saveErr := s.store.SetSetting(ctx, key, nextEncoded); saveErr != nil {
				return saveErr
			}
		}
		return nil
	}
	spec, _ := s.evm.ChainSpec(g.ChainCode)
	maxNonce, err := s.store.Read(ctx).MaxExecutorBatchNonce(ctx, store.MaxExecutorBatchNonceParams{
		ChainCode:     g.ChainCode,
		SenderAddress: strings.ToLower(s.cfg.ExecutorAddress),
	})
	if err != nil {
		return err
	}
	var minNonce uint64
	if maxNonce >= 0 {
		minNonce = uint64(maxNonce) + 1
	}
	signed, err := s.evm.SignSweep(ctx, spec, s.cfg.ExecutorAddress, minNonce, sel.call)
	if err != nil {
		if errors.Is(err, ErrRPCDisagreement) {
			return s.rpcError(ctx, g.ChainCode, err)
		}
		return err
	}
	id, now, nonce := kit.NewID("swp"), kit.NowUTC(), int64(signed.Nonce)
	err = s.store.WithinTx(ctx, func(ctx context.Context) error {
		q := s.store.Write(ctx)
		current, err := s.GetSettings(ctx)
		if err != nil {
			return err
		}
		chain, err := q.GetEVMChain(ctx, g.ChainCode)
		if err != nil {
			return err
		}
		if !current.AutoSweepEnabled || current.MaintenanceFreeze || !s.payable(chain) || sel.totalMicroUSD <= 0 || sel.totalMicroUSD < current.SweepThresholdMicroUSD {
			return kit.Conflict("sweep_paused", "Sweep conditions changed")
		}
		curMaxNonce, err := q.MaxExecutorBatchNonce(ctx, store.MaxExecutorBatchNonceParams{
			ChainCode:     g.ChainCode,
			SenderAddress: strings.ToLower(s.cfg.ExecutorAddress),
		})
		if err != nil {
			return err
		}
		if curMaxNonce >= 0 && nonce <= curMaxNonce {
			return kit.Conflict("nonce_stale", "Executor nonce was already used in a recorded batch")
		}
		if err := q.CreateSweepBatch(ctx, store.CreateSweepBatchParams{
			ID: id, AppID: sel.appID, ChainCode: g.ChainCode, TokenSymbol: sel.tokenSymbol, TokenContract: sel.tokenContract, VaultAddress: sel.call.ExpectedVault, Mode: "auto", SenderAddress: strings.ToLower(s.cfg.ExecutorAddress),
			TxHash: signed.TxHash, Nonce: &nonce, TotalMicroUsd: sel.totalMicroUSD, ItemCount: int64(len(sel.transfers)), Status: SweepStatusPending, CreatedAt: now, UpdatedAt: now,
		}); err != nil {
			return err
		}
		for _, item := range sel.transfers {
			n, err := q.ReserveTransferForSweep(ctx, store.ReserveTransferForSweepParams{ID: item.TransferID, SweepBatchID: &id, UpdatedAt: now})
			if err != nil {
				return err
			}
			if n != 1 {
				return kit.Conflict("reservation_failed", "Transfer eligibility changed")
			}
		}
		if nextEncoded != rawCursor {
			if err := q.UpsertSystemSetting(ctx, store.UpsertSystemSettingParams{
				Key:       key,
				Value:     nextEncoded,
				UpdatedAt: now,
			}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	if err := s.evm.Broadcast(ctx, g.ChainCode, signed); err != nil {
		return errors.Join(err, s.notePending(ctx, id, "Broadcast uncertain. Verify the transaction before taking action."))
	}
	return nil
}

func (s *Service) notePending(ctx context.Context, id, msg string) error {
	_, err := s.store.Write(ctx).TransitionSweepBatchStatus(ctx, store.TransitionSweepBatchStatusParams{
		ID: id, ExpectedStatus: SweepStatusPending, NextStatus: SweepStatusPending, ErrorSummary: msg, UpdatedAt: kit.NowUTC(),
	})
	return err
}

func (s *Service) CheckPendingSweeps(ctx context.Context) error {
	batches, err := s.store.Read(ctx).ListPendingSweepBatches(ctx)
	if err != nil {
		return err
	}
	var failures []error
	for _, b := range batches {
		_, err := s.reconcile(ctx, "worker", "", b, b.TxHash, "", reconcileOptions{})
		if err != nil {
			if saveErr := s.notePending(ctx, b.ID, kit.RedactSensitive(err.Error())); saveErr != nil {
				return saveErr
			}
			if toSweepBatchView(b).NeedsAttention {
				failures = append(failures, fmt.Errorf("pending sweep %s: %w", b.ID, err))
			}
		}
	}
	return errors.Join(failures...)
}

func (s *Service) RecheckSweepBatch(ctx context.Context, actor, clientIP, id string) (SweepBatchView, error) {
	b, err := s.store.Read(ctx).GetSweepBatchByID(ctx, id)
	if err != nil {
		return SweepBatchView{}, err
	}
	return s.reconcile(ctx, actor, clientIP, b, b.TxHash, "", reconcileOptions{})
}

type ResolveSweepBatchInput struct {
	ReplacementTxHash       string
	Note                    string
	AckCrossChainQuarantine bool
}

func (s *Service) ResolveSweepBatch(ctx context.Context, actor, clientIP, id string, in ResolveSweepBatchInput) (SweepBatchView, error) {
	hash, ok := kit.NormalizeHex32(in.ReplacementTxHash)
	if !ok || strings.TrimSpace(in.Note) == "" {
		return SweepBatchView{}, kit.BadRequest("invalid_evidence", "Replacement transaction and note required")
	}
	b, err := s.store.Read(ctx).GetSweepBatchByID(ctx, id)
	if err != nil {
		return SweepBatchView{}, err
	}
	if !in.AckCrossChainQuarantine && strings.EqualFold(hash, b.TxHash) {
		return SweepBatchView{}, kit.BadRequest("invalid_evidence", "Provide a different transaction hash")
	}
	return s.reconcile(ctx, actor, clientIP, b, hash, in.Note, reconcileOptions{
		ackCrossChainQuarantine: in.AckCrossChainQuarantine,
	})
}

type ConfirmOfflineSweepInput struct {
	Chain                   string
	TxHash                  string
	Note                    string
	AckCrossChainQuarantine bool
}

func (s *Service) ConfirmOfflineSweep(ctx context.Context, actor, clientIP, chainCode, txHash string) (SweepBatchView, error) {
	return s.ConfirmOfflineSweepWithInput(ctx, actor, clientIP, ConfirmOfflineSweepInput{
		Chain:  chainCode,
		TxHash: txHash,
	})
}

func (s *Service) ConfirmOfflineSweepWithInput(ctx context.Context, actor, clientIP string, in ConfirmOfflineSweepInput) (SweepBatchView, error) {
	code := strings.ToLower(strings.TrimSpace(in.Chain))
	hash, ok := kit.NormalizeHex32(in.TxHash)
	if !ok {
		return SweepBatchView{}, kit.BadRequest("invalid_tx_hash", "Invalid transaction hash")
	}
	row, err := s.store.Read(ctx).GetSweepBatchByChainTxHash(ctx, store.GetSweepBatchByChainTxHashParams{ChainCode: code, TxHash: hash})
	if err == nil {
		if row.Status != SweepStatusConfirmed {
			return SweepBatchView{}, kit.Conflict("transaction_already_tracked", "Check the original sweep batch")
		}
		return toSweepBatchView(row), nil
	}
	if !store.IsNotFound(err) {
		return SweepBatchView{}, err
	}
	return s.reconcile(ctx, actor, clientIP, store.SweepBatch{ID: kit.NewID("swp"), Mode: "offline", ChainCode: code}, hash, in.Note, reconcileOptions{
		ackCrossChainQuarantine: in.AckCrossChainQuarantine,
	})
}

// SweepComparison is read-only. Settlement still requires a complete receipt and cursor checks.
type SweepComparison struct {
	Address     string   `json:"address"`
	ExpectedRaw string   `json:"expected_raw"`
	ObservedRaw []string `json:"observed_raw"`
}

// SweepEvidenceView distinguishes confirmed, pending, reverted, and RPC-unavailable states.
type SweepEvidenceView struct {
	Status        string            `json:"status"`
	Confirmations int64             `json:"confirmations,omitempty"`
	BlockNumber   uint64            `json:"block_number,omitempty"`
	Error         string            `json:"error,omitempty"`
	Data          []SweepComparison `json:"data"`
}

func (s *Service) SweepEvidence(ctx context.Context, id string) (SweepEvidenceView, error) {
	var zero SweepEvidenceView
	q := s.store.Read(ctx)
	b, err := q.GetSweepBatchByID(ctx, id)
	if store.IsNotFound(err) {
		return zero, kit.NotFound("Sweep batch not found")
	}
	if err != nil {
		return zero, err
	}
	transfers, err := q.ListBatchTransfers(ctx, &id)
	if err != nil {
		return zero, err
	}
	totals := map[string]*big.Int{}
	for _, t := range transfers {
		if totals[t.ToAddress] == nil {
			totals[t.ToAddress] = new(big.Int)
		}
		n, ok := new(big.Int).SetString(t.RawAmount, 10)
		if !ok || n.Sign() <= 0 {
			return zero, fmt.Errorf("invalid transfer amount")
		}
		totals[t.ToAddress].Add(totals[t.ToAddress], n)
	}
	actual := map[string][]string{}
	spec, ok := s.evm.ChainSpec(b.ChainCode)
	if !ok {
		return zero, kit.NotFound("Unknown network")
	}
	out := SweepEvidenceView{Status: "pending"}
	r, err := s.evm.Receipt(ctx, spec, b.TxHash)
	if err != nil {
		if errors.Is(err, ErrRPCDisagreement) {
			return zero, readRPCError(err)
		}
		if errors.Is(err, ErrRPCUnstable) {
			out.Status = "pending"
		} else {
			out.Status = "unavailable"
			out.Error = kit.RedactSensitive(err.Error())
		}
	} else if !r.Found || r.Confirmations < spec.MinConfirmations {
		out.Status = "pending"
		out.Confirmations = r.Confirmations
	} else if !r.Success {
		out.Status = "reverted"
		out.Confirmations = r.Confirmations
		out.BlockNumber = r.BlockNumber
	} else {
		out.Status = "confirmed"
		out.Confirmations = r.Confirmations
		out.BlockNumber = r.BlockNumber
		dep, _ := s.cfg.DeploymentForChain(b.ChainCode)
		app, err := q.GetApplicationByID(ctx, b.AppID)
		if err != nil {
			return zero, err
		}
		for _, e := range r.SweptEvents {
			if !matchesDestination(e, b, dep, app.AppHashHex) {
				return zero, kit.Conflict("destination_mismatch", "Unexpected sweep destination")
			}
			addr := strings.ToLower(e.Receiver)
			if totals[addr] == nil {
				totals[addr] = new(big.Int)
			}
			actual[addr] = append(actual[addr], e.Amount)
		}
	}
	rows := make([]SweepComparison, 0, len(totals))
	for _, addr := range slices.Sorted(maps.Keys(totals)) {
		rows = append(rows, SweepComparison{Address: kit.EIP55Checksum(addr), ExpectedRaw: totals[addr].String(), ObservedRaw: actual[addr]})
	}
	out.Data = rows
	return out, nil
}
