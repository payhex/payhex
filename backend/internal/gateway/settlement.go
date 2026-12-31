package gateway

import (
	"context"
	"fmt"
	"maps"
	"math"
	"math/big"
	"slices"
	"strings"

	"github.com/payhex/payhex/backend/internal/kit"
	"github.com/payhex/payhex/backend/internal/store"
)

type reconcileOptions struct {
	ackCrossChainQuarantine bool
}

// All four paths (offline, worker, recheck, replacement) share the same evidence checks.
func (s *Service) reconcile(ctx context.Context, actor, ip string, b store.SweepBatch, hash, note string, opts reconcileOptions) (SweepBatchView, error) {
	var empty SweepBatchView
	offline := b.Mode == "offline"
	if !offline && b.Status != SweepStatusPending {
		return toSweepBatchView(b), nil
	}
	if opts.ackCrossChainQuarantine && strings.TrimSpace(note) == "" {
		return empty, kit.BadRequest("missing_note", "Audit note is required to confirm historical cross-chain quarantined sweep", "note")
	}
	code := b.ChainCode
	dep, ok := s.cfg.DeploymentForChain(code)
	if !ok || s.evm == nil || len(s.cfg.RPCURLsForChain(code)) < 2 {
		return empty, kit.Conflict("chain_unavailable", "Two independent providers required")
	}
	spec, ok := s.evm.ChainSpec(code)
	if !ok || spec.ChainID != dep.ChainID {
		return empty, kit.Conflict("chain_mismatch", "Deployment does not match the network")
	}
	r, err := s.evm.Receipt(ctx, spec, hash)
	if err != nil {
		return empty, s.rpcError(ctx, code, err)
	}
	blockHash, validBlockHash := kit.NormalizeHex32(r.BlockHash)
	if !validBlockHash || !r.Found || r.BlockNumber == 0 || r.BlockNumber > math.MaxInt64 || r.Confirmations < spec.MinConfirmations {
		return empty, kit.Conflict("receipt_pending", "Receipt has insufficient confirmations")
	}
	if !offline && (b.Nonce == nil || b.SenderAddress == "" || !strings.EqualFold(b.SenderAddress, r.Sender) || uint64(*b.Nonce) != r.Nonce) {
		return empty, kit.Conflict("sender_mismatch", "Expected the original executor and nonce")
	}
	if !r.Success && (offline || len(r.SweptEvents) > 0) {
		return empty, kit.Conflict("sweep_reverted", "No successful sweep")
	}
	superseded := r.Success && !offline && !strings.EqualFold(hash, b.TxHash) && len(r.SweptEvents) == 0
	var expectedBalances map[string]string
	if superseded {
		// Empty input and logs alone cannot establish that the balances are intact.
		if r.To == "" || r.Input != "0x" || r.LogCount != 0 || r.LogsHash == "" || strings.TrimSpace(note) == "" {
			return empty, kit.Conflict("replacement_unverified", "Incomplete replacement evidence")
		}
		expectedBalances, err = s.checkSupersededBalances(ctx, b)
		if err != nil {
			return empty, err
		}
	} else if r.Success {
		if len(r.SweptEvents) == 0 || len(r.SweptEvents) > maxSaltsPerBatch {
			return empty, kit.Conflict("event_count", "Expected 1–32 sweep events")
		}
		if offline {
			first := r.SweptEvents[0]
			for _, token := range spec.Tokens {
				if strings.EqualFold(token.Contract, first.Token) {
					b.TokenSymbol, b.TokenContract = token.Symbol, token.Contract
					break
				}
			}
			if b.TokenSymbol == "" || !strings.EqualFold(first.Deployer, dep.ReceiverDeployer) {
				return empty, kit.Conflict("unknown_sweep", "Unknown deployer or token")
			}
			b.VaultAddress, err = s.evm.Vault(ctx, code, first.AppHash, b.TokenContract)
			if err != nil {
				return empty, s.rpcError(ctx, code, err)
			}
		}
	}
	now := kit.NowUTC()
	var result store.SweepBatch
	err = s.store.WithinTx(ctx, func(ctx context.Context) error {
		q := s.store.Write(ctx)
		chain, err := q.GetEVMChain(ctx, code)
		if err != nil {
			return err
		}
		if halted(chain) || chain.LastScanOkAt == nil || chain.LastScannedHash == "" || chain.ScanStartBlock == 0 || chain.ScanStartBlock > int64(r.BlockNumber) || chain.LastScannedBlock < int64(r.BlockNumber) ||
			(chain.LastScannedBlock == int64(r.BlockNumber) && !strings.EqualFold(chain.LastScannedHash, blockHash)) {
			return kit.Conflict("scan_pending", "Scanner must cover the receipt block before reconciliation")
		}
		if !offline {
			current, err := q.GetSweepBatchByID(ctx, b.ID)
			if err != nil {
				return err
			}
			if current.Status != SweepStatusPending {
				result = current
				return nil
			}
		}
		status := SweepStatusConfirmed
		reason := ""
		var items []store.Transfer
		var crossChainQuarantined []string
		if superseded {
			status, reason = SweepStatusVoided, "superseded"
			currentExpected, err := reservedSupersededExpectations(ctx, q, b)
			if err != nil {
				return err
			}
			if !maps.Equal(expectedBalances, currentExpected) {
				return kit.Conflict("reservation_changed", "Receiver ledger changed during verification; retry")
			}
		} else if r.Success {
			items, crossChainQuarantined, err = matchSweptEvents(ctx, q, &b, dep, r, blockHash, note, opts)
			if err != nil {
				return err
			}
		} else {
			status, reason = SweepStatusVoided, "reverted"
		}
		if offline {
			if err := q.CreateSweepBatch(ctx, store.CreateSweepBatchParams{
				ID: b.ID, AppID: b.AppID, ChainCode: code, TokenSymbol: b.TokenSymbol, TokenContract: b.TokenContract, VaultAddress: b.VaultAddress, Mode: b.Mode, TxHash: hash,
				SenderAddress: r.Sender, TotalMicroUsd: b.TotalMicroUsd, ItemCount: b.ItemCount, Status: status, CreatedAt: now, UpdatedAt: now,
			}); err != nil {
				return err
			}
		} else {
			n, err := q.TransitionSweepBatchStatus(ctx, store.TransitionSweepBatchStatusParams{ID: b.ID, ExpectedStatus: SweepStatusPending, NextStatus: status, NextTxHash: hash, VoidReason: reason, UpdatedAt: now})
			if err != nil {
				return err
			}
			if n != 1 {
				return fmt.Errorf("sweep transition conflict")
			}
			if status == SweepStatusVoided {
				if err := q.ReleaseVoidedSweepTransfers(ctx, store.ReleaseVoidedSweepTransfersParams{SweepBatchID: &b.ID, UpdatedAt: now}); err != nil {
					return err
				}
			}
		}
		n, err := q.RecordSweepEvidence(ctx, store.RecordSweepEvidenceParams{ID: b.ID, BlockNumber: int64(r.BlockNumber), BlockHash: blockHash})
		if err != nil {
			return err
		}
		if n != 1 {
			return fmt.Errorf("sweep evidence conflict")
		}
		for _, t := range items {
			n, err := q.RecordSweepTransfer(ctx, store.RecordSweepTransferParams{BatchID: &b.ID, SweptAt: &now, TxHash: hash, LogIndex: t.SweepLogIndex, UpdatedAt: now, ID: t.ID, PreviousBatchID: t.SweepBatchID})
			if err != nil {
				return err
			}
			if n != 1 {
				return fmt.Errorf("sweep transfer conflict")
			}
		}
		result, err = q.GetSweepBatchByID(ctx, b.ID)
		if err != nil {
			return err
		}
		auditAction := "sweeps." + status
		auditDetail := map[string]any{
			"chain": code, "tx_hash": hash, "original_tx_hash": b.TxHash,
			"block": r.BlockNumber, "block_hash": blockHash, "note": note, "reason": reason,
		}
		if status == SweepStatusConfirmed && len(crossChainQuarantined) > 0 {
			auditAction = "sweeps.confirmed_quarantined_history"
			auditDetail["cross_chain_quarantine_ack"] = true
			auditDetail["quarantined_receivers"] = crossChainQuarantined
		}
		return s.store.AppendAudit(ctx, actor, auditAction, "sweep_batch", b.ID, auditDetail, ip)
	})
	return toSweepBatchView(result), err
}

// Historical receipts must not consume later deposits, even in the same block.
func matchSweptEvents(ctx context.Context, q *store.Queries, b *store.SweepBatch, dep kit.ChainDeployment, r TxReceiptStatus, blockHash, note string, opts reconcileOptions) ([]store.Transfer, []string, error) {
	mismatch := kit.Conflict("sweep_mismatch", "Sweep evidence does not match the ledger")
	offline := b.Mode == "offline"
	byReceiver := make(map[string][]store.Transfer)
	if !offline {
		reserved, err := q.ListBatchTransfers(ctx, &b.ID)
		if err != nil {
			return nil, nil, err
		}
		for _, t := range reserved {
			byReceiver[t.ReceiverID] = append(byReceiver[t.ReceiverID], t)
		}
		if len(byReceiver) != len(r.SweptEvents) {
			return nil, nil, mismatch
		}
	}
	var items []store.Transfer
	var crossChainQuarantined []string
	var appHash string
	var total int64
	seen := map[string]bool{}
	for i, e := range r.SweptEvents {
		address, ok := kit.NormalizeAddress(e.Receiver)
		if !ok || seen[address] || (i > 0 && e.LogIndex <= r.SweptEvents[i-1].LogIndex) {
			return nil, nil, mismatch
		}
		seen[address] = true
		receiver, err := q.GetReceiverAddressByHex(ctx, address)
		if err != nil {
			return nil, nil, err
		}
		if offline && i == 0 {
			b.AppID = receiver.AppID
		}
		if receiver.QuarantinedAt != nil {
			var risk store.Transfer
			var riskFound bool
			if receiver.QuarantineTransferID != "" {
				tr, err := q.GetTransferByID(ctx, receiver.QuarantineTransferID)
				if err != nil && !store.IsNotFound(err) {
					return nil, nil, err
				}
				if err == nil && tr.ReceiverID == receiver.ID {
					risk = tr
					riskFound = true
				}
			}
			// Same-chain quarantine (both KYT-flagged and manual rejection) has an authoritative block/log order.
			// Never allow overriding a sweep that occurred at or after the same-chain quarantine transfer.
			if riskFound && risk.ChainCode == b.ChainCode && risk.BlockNumber > 0 {
				if int64(r.BlockNumber) > risk.BlockNumber ||
					(int64(r.BlockNumber) == risk.BlockNumber && (!strings.EqualFold(risk.BlockHash, blockHash) || int64(e.LogIndex) >= risk.LogIndex)) {
					return nil, nil, kit.Conflict("quarantine_order_unknown", "Cannot establish that the sweep preceded same-chain quarantine")
				}
			} else {
				// Cross-chain quarantine has no shared block ordering; require explicit audited operator confirmation.
				if !opts.ackCrossChainQuarantine || strings.TrimSpace(note) == "" {
					return nil, nil, kit.Conflict("quarantine_order_unknown", "Cross-chain quarantine requires explicit audited historical reconciliation")
				}
				crossChainQuarantined = append(crossChainQuarantined, address)
			}
		}
		if receiver.AppID != b.AppID {
			return nil, nil, mismatch
		}
		if i == 0 {
			app, err := q.GetApplicationByID(ctx, b.AppID)
			if err != nil {
				return nil, nil, err
			}
			appHash = app.AppHashHex
		}
		if !matchesDestination(e, *b, dep, appHash) {
			return nil, nil, mismatch
		}
		rows := byReceiver[receiver.ID]
		if offline {
			rows, err = q.ListTransfersBeforeSweep(ctx, store.ListTransfersBeforeSweepParams{ChainCode: b.ChainCode, TokenContract: b.TokenContract, ReceiverID: receiver.ID, BlockNumber: int64(r.BlockNumber), LogIndex: int64(e.LogIndex)})
			if err != nil {
				return nil, nil, err
			}
		}
		sum := new(big.Int)
		for _, t := range rows {
			if t.AppID != b.AppID || t.ChainCode != b.ChainCode || !strings.EqualFold(t.TokenContract, e.Token) || !strings.EqualFold(t.ToAddress, address) || t.KytStatus != KYTStatusClean || (t.Status != TransferStatusCredited && t.Status != TransferStatusBelowMinimum && !(offline && t.Status == TransferStatusTreasuryOnly)) || t.SweptAt != nil || uint64(t.BlockNumber) > r.BlockNumber || (uint64(t.BlockNumber) == r.BlockNumber && (uint64(t.LogIndex) >= e.LogIndex || !strings.EqualFold(t.BlockHash, blockHash))) {
				return nil, nil, mismatch
			}
			n, ok := new(big.Int).SetString(t.RawAmount, 10)
			if !ok || n.Sign() <= 0 || t.AmountMicroUsd > math.MaxInt64-total {
				return nil, nil, mismatch
			}
			sum.Add(sum, n)
			total += t.AmountMicroUsd
			logIndex := int64(e.LogIndex)
			t.SweepLogIndex = &logIndex
			items = append(items, t)
		}
		if sum.Sign() <= 0 || sum.String() != e.Amount {
			return nil, nil, kit.Conflict("sweep_amount_mismatch", fmt.Sprintf("Receiver %s expected %s raw units, observed %s", address, sum, e.Amount))
		}
	}
	if offline {
		b.TotalMicroUsd = total
		b.ItemCount = int64(len(items))
	}
	if b.ItemCount != int64(len(items)) || total != b.TotalMicroUsd {
		return nil, nil, mismatch
	}
	return items, crossChainQuarantined, nil
}

func matchesDestination(e SweptLogEvent, b store.SweepBatch, dep kit.ChainDeployment, appHash string) bool {
	return strings.EqualFold(e.Deployer, dep.ReceiverDeployer) &&
		strings.EqualFold(e.Token, b.TokenContract) && strings.EqualFold(e.Vault, b.VaultAddress) &&
		strings.EqualFold(e.AppHash, appHash)
}

// reservedSupersededExpectations validates the pending batch reservation and computes each
// reserved receiver's full expected on-chain raw token balance across ALL unswept ledger transfers
// (including post-reservation deposits, 1-wei dust, manual_review/rejected transfers, and
// quarantined receivers — releasing a voided reservation never clears receiver quarantine).
func reservedSupersededExpectations(ctx context.Context, q *store.Queries, b store.SweepBatch) (map[string]string, error) {
	rows, err := q.ListBatchTransfers(ctx, &b.ID)
	if err != nil {
		return nil, err
	}
	invalid := kit.Conflict("reservation_changed", "Reserved funds require manual review")
	if len(rows) == 0 || int64(len(rows)) != b.ItemCount {
		return nil, invalid
	}
	receiverAddr := make(map[string]string)
	var total int64
	for _, t := range rows {
		if t.AppID != b.AppID || t.ChainCode != b.ChainCode || !strings.EqualFold(t.TokenContract, b.TokenContract) ||
			t.KytStatus != KYTStatusClean || t.SweptAt != nil || (t.Status != TransferStatusCredited && t.Status != TransferStatusBelowMinimum) {
			return nil, invalid
		}
		if _, seen := receiverAddr[t.ReceiverID]; !seen {
			r, err := q.GetReceiverAddressByID(ctx, t.ReceiverID)
			if err != nil {
				return nil, err
			}
			if !strings.EqualFold(r.Address, t.ToAddress) {
				return nil, invalid
			}
			receiverAddr[t.ReceiverID] = strings.ToLower(r.Address)
		}
		n, ok := new(big.Int).SetString(t.RawAmount, 10)
		if !ok || n.Sign() <= 0 || t.AmountMicroUsd > math.MaxInt64-total {
			return nil, invalid
		}
		total += t.AmountMicroUsd
	}
	if total != b.TotalMicroUsd {
		return nil, invalid
	}
	expected := make(map[string]string, len(receiverAddr))
	for receiverID, addr := range receiverAddr {
		unswept, err := q.ListUnsweptTransfersByReceiver(ctx, store.ListUnsweptTransfersByReceiverParams{
			ReceiverID:    receiverID,
			ChainCode:     b.ChainCode,
			TokenContract: b.TokenContract,
		})
		if err != nil {
			return nil, err
		}
		sum := new(big.Int)
		for _, u := range unswept {
			if u.SweepBatchID != nil && *u.SweepBatchID != b.ID {
				return nil, invalid
			}
			n, ok := new(big.Int).SetString(u.RawAmount, 10)
			if !ok || n.Sign() <= 0 {
				return nil, invalid
			}
			sum.Add(sum, n)
		}
		if sum.Sign() <= 0 {
			return nil, invalid
		}
		expected[addr] = sum.String()
	}
	return expected, nil
}

func (s *Service) checkSupersededBalances(ctx context.Context, b store.SweepBatch) (map[string]string, error) {
	expected, err := reservedSupersededExpectations(ctx, s.store.Read(ctx), b)
	if err != nil {
		return nil, err
	}
	for _, address := range slices.Sorted(maps.Keys(expected)) {
		v, err := s.evm.Balance(ctx, b.ChainCode, b.TokenContract, address)
		if err != nil {
			return nil, s.rpcError(ctx, b.ChainCode, err)
		}
		if v != expected[address] {
			return nil, kit.Conflict("balance_mismatch", "Replacement requires matching receiver balances")
		}
	}
	return expected, nil
}
