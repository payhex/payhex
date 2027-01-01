package gateway

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/payhex/payhex/backend/internal/kit"
	"github.com/payhex/payhex/backend/internal/store"
)

func halted(c store.EvmChain) bool {
	return strings.HasPrefix(c.LastScanError, "RPC_DISAGREEMENT") || strings.HasPrefix(c.LastScanError, "CHAIN_REORG")
}

func (s *Service) payable(c store.EvmChain) bool {
	return c.Enabled != 0 && s.scanHealthy(c)
}

func (s *Service) scanHealthy(c store.EvmChain) bool {
	if c.LastScanError != "" || !s.cfg.IsChainPayable(c.Code) {
		return false
	}
	if s.cfg.DevMode {
		return true
	}
	if c.LastScanOkAt == nil {
		return false
	}
	at, err := time.Parse(time.RFC3339, *c.LastScanOkAt)
	age := time.Since(at)
	return err == nil && age >= 0 && age < 5*time.Minute
}

func (s *Service) rpcError(ctx context.Context, code string, err error) error {
	if errors.Is(err, ErrRPCDisagreement) {
		if saveErr := s.recordScanError(ctx, code, err.Error(), "p0"); saveErr != nil {
			return saveErr
		}
	}
	return readRPCError(err)
}

func readRPCError(err error) error {
	if errors.Is(err, ErrRPCDisagreement) {
		return kit.Conflict("rpc_disagreement", "Network evidence disagrees")
	}
	return kit.BadGateway("rpc_unavailable", "Network evidence is incomplete. Retry later")
}

var (
	errScanCursorChanged  = errors.New("scan cursor changed")
	errGovernanceMismatch = errors.New("contract governance check failed")
)

const (
	transientScanAlertThreshold = 3
	scanAlertCooldown           = 30 * time.Minute
)

func (s *Service) ScanAllChains(ctx context.Context) error {
	if s.evm == nil {
		return nil
	}
	if s.scanAlerts == nil {
		s.scanAlerts = make(map[string]scanAlertStreak)
	}
	chains, err := s.store.Read(ctx).ListEVMChains(ctx)
	if err != nil {
		return err
	}
	for _, ch := range chains {
		if halted(ch) || !s.cfg.IsChainPayable(ch.Code) || len(s.cfg.RPCURLsForChain(ch.Code)) < 2 {
			continue
		}
		spec, ok := s.evm.ChainSpec(ch.Code)
		if !ok {
			continue
		}
		expectedStart, err := s.scanChain(ctx, spec, ch)
		if err == nil {
			delete(s.scanAlerts, ch.Code)
			continue
		}
		if errors.Is(err, errScanCursorChanged) {
			continue
		}
		now := time.Now().UTC()
		st := s.scanAlerts[ch.Code]
		st.consecutive++

		severity := "p1"
		shouldNotify := false
		switch {
		case errors.Is(err, ErrRPCDisagreement):
			severity = "p0"
			shouldNotify = true
		case errors.Is(err, errGovernanceMismatch):
			shouldNotify = st.lastNotifiedAt.IsZero() || now.Sub(st.lastNotifiedAt) >= scanAlertCooldown
		default:
			shouldNotify = st.consecutive >= transientScanAlertThreshold &&
				(st.lastNotifiedAt.IsZero() || now.Sub(st.lastNotifiedAt) >= scanAlertCooldown)
		}

		notified, saveErr := s.recordScanErrorForCursor(ctx, ch.Code, expectedStart, ch.LastScannedBlock, ch.LastScannedHash, err.Error(), severity, shouldNotify)
		if saveErr != nil {
			return saveErr
		}
		if notified {
			st.lastNotifiedAt = now
		}
		s.scanAlerts[ch.Code] = st
	}
	return nil
}

func (s *Service) scanChain(ctx context.Context, spec EVMChainSpec, ch store.EvmChain) (int64, error) {
	parent := ctx
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	expectedStart := ch.ScanStartBlock
	// Refresh governance on startup, recovery and each thirty-minute boundary.
	const interval = 30 * time.Minute
	if !s.cfg.DevMode && (ch.LastScanOkAt == nil || ch.LastScanError != "" || *ch.LastScanOkAt < time.Now().UTC().Truncate(interval).Format(time.RFC3339)) {
		st := s.evm.Inspect(ctx, spec, s.cfg.SafeOwner, s.cfg.ExecutorAddress)
		if strings.HasPrefix(st.Error, ErrRPCDisagreement.Error()) {
			return expectedStart, ErrRPCDisagreement
		}
		if st.Error != "" {
			return expectedStart, fmt.Errorf("deployment unavailable: %s", st.Error)
		}
		if !st.OwnerMatches || !st.ImplementationMatches || !st.AllTokensWhitelisted || st.Paused {
			return expectedStart, fmt.Errorf("%w: owner=%v impl=%v tokens=%v paused=%v", errGovernanceMismatch, st.OwnerMatches, st.ImplementationMatches, st.AllTokensWhitelisted, st.Paused)
		}
	}
	cursor := ch.LastScannedBlock
	if cursor == 0 {
		cursor = ch.ScanStartBlock
	}
	var ids []string
	loadReceivers := func() ([]string, error) {
		receivers, err := s.store.Read(ctx).ListActiveScanReceiverAddresses(ctx, time.Now().UTC().Add(-7*24*time.Hour).Format(time.RFC3339))
		if err != nil {
			return nil, err
		}
		addresses := make([]string, 0, len(receivers))
		ids = make([]string, 0, len(receivers))
		for _, r := range receivers {
			ids = append(ids, r.ID)
			addresses = append(addresses, r.Address)
		}
		return addresses, nil
	}
	result, err := s.evm.Scan(ctx, spec, uint64(cursor), ch.LastScannedHash, loadReceivers)
	if ch.LastScannedBlock == 0 && ch.ScanStartBlock == 0 && result.FromBlock > 0 {
		n, pinErr := s.store.Write(parent).PinScanStart(parent, store.PinScanStartParams{Code: ch.Code, ScanStartBlock: int64(result.FromBlock)})
		if pinErr != nil {
			return expectedStart, pinErr
		}
		if n != 1 {
			return expectedStart, errScanCursorChanged
		}
		expectedStart = int64(result.FromBlock)
	}
	if err != nil {
		return expectedStart, err
	}
	screened := make(map[string]KYTResult)
	for _, tx := range result.Transfers {
		if err := ctx.Err(); err != nil {
			return expectedStart, err
		}
		if tx.Confirmations < spec.MinConfirmations {
			if _, err := s.observePending(ctx, spec, tx); err != nil {
				return expectedStart, err
			}
			continue
		}
		if _, err := s.ingestConfirmed(ctx, tx, screened); err != nil {
			return expectedStart, err
		}
	}
	now := kit.NowUTC()
	err = s.store.WithinTx(ctx, func(ctx context.Context) error {
		q := s.store.Write(ctx)
		n, err := q.UpdateEVMChainScanSuccess(ctx, store.UpdateEVMChainScanSuccessParams{
			FirstBlock:         int64(result.FromBlock),
			LastScannedBlock:   int64(result.Block),
			LastScannedHash:    strings.ToLower(result.Hash),
			LastScanOkAt:       &now,
			UpdatedAt:          now,
			Code:               ch.Code,
			ExpectedStartBlock: expectedStart,
			PreviousBlock:      ch.LastScannedBlock,
			PreviousHash:       ch.LastScannedHash,
		})
		if err != nil {
			return err
		}
		if n != 1 {
			return errScanCursorChanged
		}
		if result.FromBlock == 0 || len(ids) == 0 {
			return nil
		}
		for scope := range slices.Chunk(ids, 500) {
			if err := q.ClearScannedPending(ctx, store.ClearScannedPendingParams{ChainCode: ch.Code, FirstBlock: int64(result.FromBlock), LastBlock: int64(result.Block), ReceiverIds: scope}); err != nil {
				return err
			}
		}
		return nil
	})
	return expectedStart, err
}

// A delayed receipt must not recreate a pending row after a confirmed credit.
func (s *Service) observePending(ctx context.Context, spec EVMChainSpec, tx OnChainTransfer) (CheckTxResult, error) {
	var result CheckTxResult
	err := s.store.WithinTx(ctx, func(ctx context.Context) error {
		q := s.store.Write(ctx)
		key := store.GetTransferByTxLogParams{ChainCode: tx.Chain, TxHash: strings.ToLower(tx.TxHash), LogIndex: int64(tx.LogIndex)}
		if confirmed, err := q.GetTransferByTxLog(ctx, key); err == nil {
			if !sameTransfer(confirmed, tx) {
				return ErrRPCDisagreement
			}
			result.MatchedTransfers = []TransferView{toTransferView(confirmed)}
			return nil
		} else if !store.IsNotFound(err) {
			return err
		}
		chain, err := q.GetEVMChain(ctx, tx.Chain)
		if err != nil {
			return err
		}
		if chain.ScanStartBlock > 0 && int64(tx.BlockNumber) >= chain.ScanStartBlock && int64(tx.BlockNumber) <= chain.LastScannedBlock {
			return nil
		}
		rcv, err := q.GetReceiverAddressByHex(ctx, strings.ToLower(tx.ToAddress))
		if err != nil {
			return err
		}
		now := kit.NowUTC()
		row, err := q.UpsertPendingTransfer(ctx, store.UpsertPendingTransferParams{
			ID:               kit.NewID("pnd"),
			ChainCode:        tx.Chain,
			TxHash:           strings.ToLower(tx.TxHash),
			LogIndex:         int64(tx.LogIndex),
			ReceiverID:       rcv.ID,
			OwnerKind:        rcv.OwnerKind,
			OwnerID:          rcv.OwnerID,
			TokenSymbol:      tx.TokenSymbol,
			TokenContract:    strings.ToLower(tx.TokenContract),
			FromAddress:      strings.ToLower(tx.FromAddress),
			ToAddress:        rcv.Address,
			BlockNumber:      int64(tx.BlockNumber),
			Confirmations:    tx.Confirmations,
			MinConfirmations: spec.MinConfirmations,
			RawAmount:        tx.RawAmount,
			AmountMicroUsd:   tx.AmountMicroUSD,
			DetectedAt:       now,
			UpdatedAt:        now,
		})
		if err != nil {
			return err
		}
		result.PendingTransfers = []PendingTransferView{toPendingTransferView(row)}
		return nil
	})
	return result, err
}

func (s *Service) recordScanErrorForCursor(ctx context.Context, chainCode string, expectedStart, prevBlock int64, prevHash, msg, severity string, notify bool) (bool, error) {
	safe := kit.RedactSensitive(msg)
	n, err := s.store.Write(ctx).UpdateEVMChainScanErrorCAS(ctx, store.UpdateEVMChainScanErrorCASParams{
		LastScanError:      safe,
		UpdatedAt:          kit.NowUTC(),
		Code:               chainCode,
		ExpectedStartBlock: expectedStart,
		PreviousBlock:      prevBlock,
		PreviousHash:       prevHash,
	})
	if err != nil {
		return false, err
	}
	if n == 1 && notify && s.alerter != nil {
		s.alerter.Notify(ctx, severity, "EVM scanner alert ("+chainCode+")", safe)
		return true, nil
	}
	return false, nil
}

func (s *Service) recordScanError(ctx context.Context, chainCode, msg, severity string) error {
	safe := kit.RedactSensitive(msg)
	err := s.store.Write(ctx).UpdateEVMChainScanError(ctx, store.UpdateEVMChainScanErrorParams{
		LastScanError: safe,
		UpdatedAt:     kit.NowUTC(),
		Code:          chainCode,
	})
	if s.alerter != nil {
		s.alerter.Notify(ctx, severity, "EVM scanner alert ("+chainCode+")", safe)
	}
	return err
}

func ensureChainActive(ctx context.Context, q *store.Queries, code string) error {
	chain, err := q.GetEVMChain(ctx, code)
	if err != nil {
		return err
	}
	if halted(chain) {
		return kit.Conflict("chain_halted", "Network paused for review")
	}
	return nil
}

// Confirmations can grow between reads. The identity and contents of a confirmed log cannot change.
func sameTransfer(t store.Transfer, tx OnChainTransfer) bool {
	return t.BlockNumber == int64(tx.BlockNumber) && strings.EqualFold(t.BlockHash, tx.BlockHash) &&
		strings.EqualFold(t.TokenContract, tx.TokenContract) && t.RawAmount == tx.RawAmount &&
		strings.EqualFold(t.FromAddress, tx.FromAddress) && strings.EqualFold(t.ToAddress, tx.ToAddress)
}

// IngestConfirmedTransfer idempotently ingests a confirmed on-chain transfer with
// Dual Fail-Closed KYT (outside SQLite tx), permanent black-U quarantine, and atomic ledger/webhook writes.
func (s *Service) IngestConfirmedTransfer(ctx context.Context, tx OnChainTransfer) (store.Transfer, error) {
	return s.ingestConfirmed(ctx, tx, nil)
}
func (s *Service) ingestConfirmed(ctx context.Context, tx OnChainTransfer, cache map[string]KYTResult) (store.Transfer, error) {
	if s.evm == nil {
		return store.Transfer{}, kit.ServiceUnavailable("evm_unconfigured", "Chain scanner is unavailable", 30)
	}
	spec, ok := s.evm.ChainSpec(tx.Chain)
	if !ok || tx.Confirmations < spec.MinConfirmations {
		return store.Transfer{}, kit.Conflict("unconfirmed_transfer", "Transfer is not confirmed")
	}
	validAmount := false
	for _, tk := range spec.Tokens {
		if tk.Symbol == tx.TokenSymbol && strings.EqualFold(tk.Contract, tx.TokenContract) {
			micro, err := kit.RawTokenToMicroUSD(tx.RawAmount, tk.Decimals)
			validAmount = err == nil && micro == tx.AmountMicroUSD
			break
		}
	}
	if !validAmount || tx.RawAmount == "0" {
		return store.Transfer{}, kit.BadRequest("invalid_transfer", "Invalid token or amount")
	}
	txHash, validTx := kit.NormalizeHex32(tx.TxHash)
	_, validBlock := kit.NormalizeHex32(tx.BlockHash)
	if !validTx || !validBlock || tx.BlockNumber == 0 {
		return store.Transfer{}, kit.BadRequest("invalid_transfer", "Invalid transaction or block")
	}
	toAddr := strings.ToLower(strings.TrimSpace(tx.ToAddress))
	if existing, err := s.store.Read(ctx).GetTransferByTxLog(ctx, store.GetTransferByTxLogParams{
		ChainCode: tx.Chain,
		TxHash:    txHash,
		LogIndex:  int64(tx.LogIndex),
	}); err == nil {
		if !sameTransfer(existing, tx) {
			return store.Transfer{}, s.rpcError(ctx, tx.Chain, ErrRPCDisagreement)
		}
		return existing, nil
	} else if !store.IsNotFound(err) {
		return store.Transfer{}, err
	}

	if _, err := s.store.Read(ctx).GetReceiverAddressByHex(ctx, toAddr); err != nil {
		return store.Transfer{}, err
	}

	// Execute Dual Fail-Closed KYT strictly OUTSIDE the SQLite write transaction.
	key := tx.Chain + ":" + strings.ToLower(tx.FromAddress)
	kytRes, found := cache[key]
	if !found {
		if deadline, ok := ctx.Deadline(); cache != nil && ok && time.Until(deadline) < time.Second {
			return store.Transfer{}, context.DeadlineExceeded
		}
		kytRes = s.screenAddress(ctx, tx.Chain, tx.FromAddress)
		if err := ctx.Err(); err != nil {
			return store.Transfer{}, err
		}
		if cache != nil && (kytRes.Status == KYTStatusClean || kytRes.Status == KYTStatusFlagged) {
			cache[key] = kytRes
		}
	}

	var created store.Transfer
	var alertReason string

	err := s.store.WithinTx(ctx, func(txCtx context.Context) error {
		q := s.store.Write(txCtx)
		if err := ensureChainActive(txCtx, q, tx.Chain); err != nil {
			return err
		}
		if existing, err := q.GetTransferByTxLog(txCtx, store.GetTransferByTxLogParams{
			ChainCode: tx.Chain,
			TxHash:    txHash,
			LogIndex:  int64(tx.LogIndex),
		}); err == nil {
			if !sameTransfer(existing, tx) {
				return ErrRPCDisagreement
			}
			created = existing
			return nil
		} else if !store.IsNotFound(err) {
			return err
		}

		// Re-read receiver, application, and payment_order INSIDE the write tx to prevent TOCTOU races.
		rcv, err := q.GetReceiverAddressByHex(txCtx, toAddr)
		if err != nil {
			return err
		}
		a, err := q.GetApplicationByID(txCtx, rcv.AppID)
		if err != nil {
			return err
		}
		var orderRow *store.PaymentOrder
		if rcv.OwnerKind == OwnerPaymentOrder {
			ord, err := q.GetPaymentOrderByID(txCtx, rcv.OwnerID)
			if err != nil {
				return err
			}
			orderRow = &ord
		}

		status, manualReason, quarantineNow, reasonAlert := decideTransferOutcome(tx.Chain, txHash, tx.FromAddress, tx.AmountMicroUSD, kytRes, rcv, a, orderRow)
		alertReason = reasonAlert

		now := kit.NowUTC()
		txfID := kit.NewID("txf")
		var creditedAt *string
		if status == TransferStatusCredited {
			creditedAt = &now
		}
		if err := q.CreateTransfer(txCtx, store.CreateTransferParams{
			ID:             txfID,
			AppID:          a.ID,
			ReceiverID:     rcv.ID,
			OwnerKind:      rcv.OwnerKind,
			OwnerID:        rcv.OwnerID,
			ChainCode:      tx.Chain,
			TokenSymbol:    tx.TokenSymbol,
			TokenContract:  strings.ToLower(tx.TokenContract),
			TxHash:         txHash,
			LogIndex:       int64(tx.LogIndex),
			FromAddress:    strings.ToLower(tx.FromAddress),
			ToAddress:      rcv.Address,
			BlockNumber:    int64(tx.BlockNumber),
			BlockHash:      strings.ToLower(tx.BlockHash),
			Confirmations:  tx.Confirmations,
			RawAmount:      tx.RawAmount,
			AmountMicroUsd: tx.AmountMicroUSD,
			KytStatus:      kytRes.Status,
			KytSummary:     kytRes.Summary,
			KytDetailJson:  kytRes.Detail,
			Status:         status,
			ManualReason:   manualReason,
			CreditedAt:     creditedAt,
			CreatedAt:      now,
			UpdatedAt:      now,
		}); err != nil {
			return err
		}
		if err := q.DeletePendingTransfer(txCtx, store.DeletePendingTransferParams{
			ChainCode: tx.Chain,
			TxHash:    txHash,
			LogIndex:  int64(tx.LogIndex),
		}); err != nil {
			return err
		}

		created, err = q.GetTransferByID(txCtx, txfID)
		if err != nil {
			return err
		}

		if quarantineNow {
			if err := s.quarantineAndEmitTx(txCtx, q, a, rcv, "kyt_flagged:"+kytRes.Summary, kytRes.Summary, txfID); err != nil {
				return err
			}
		}

		switch status {
		case TransferStatusCredited, TransferStatusBelowMinimum:
			return applyCreditAndNotifyTx(txCtx, q, created, false, now)
		case TransferStatusManualReview:
			var extUser, extOrder string
			meta := map[string]string{}
			if rcv.OwnerKind == OwnerDepositAccount {
				da, err := q.GetDepositAccountByID(txCtx, rcv.OwnerID)
				if err != nil {
					return err
				}
				extUser = da.ExternalUserID
				meta = kit.ParseMetadata(da.MetadataJson)
			} else if orderRow != nil {
				extOrder = orderRow.ExternalOrderID
				meta = kit.ParseMetadata(orderRow.MetadataJson)
			}
			return enqueueWebhookEventTx(txCtx, q, a.ID, "evt_rev_"+txfID, EventDepositManualReview, ManualReviewEventData{
				TransferID:      txfID,
				OwnerKind:       rcv.OwnerKind,
				OwnerID:         rcv.OwnerID,
				ExternalUserID:  extUser,
				ExternalOrderID: extOrder,
				Metadata:        meta,
				Chain:           created.ChainCode,
				TokenSymbol:     created.TokenSymbol,
				TokenContract:   created.TokenContract,
				TxHash:          created.TxHash,
				LogIndex:        created.LogIndex,
				FromAddress:     kit.EIP55Checksum(created.FromAddress),
				ToAddress:       kit.EIP55Checksum(created.ToAddress),
				RawAmount:       created.RawAmount,
				AmountMicroUSD:  created.AmountMicroUsd,
				AmountUSD:       kit.FormatMicroUSD(created.AmountMicroUsd),
				Reason:          manualReason,
				KytStatus:       kytRes.Status,
			})
		}
		return nil
	})
	if errors.Is(err, ErrRPCDisagreement) {
		return store.Transfer{}, s.rpcError(ctx, tx.Chain, err)
	}
	if err != nil {
		return store.Transfer{}, err
	}
	if alertReason != "" && s.alerter != nil {
		s.alerter.Notify(ctx, "p1", "Transfer requires manual review / KYT alert", alertReason)
	}
	return created, nil
}

func decideTransferOutcome(
	chainCode, txHash, fromAddr string,
	amountMicro int64,
	kytRes KYTResult,
	rcv store.ReceiverAddress,
	a store.Application,
	orderRow *store.PaymentOrder,
) (status, manualReason string, quarantineNow bool, alertReason string) {
	switch {
	case kytRes.Status == KYTStatusFlagged:
		return TransferStatusManualReview, "kyt_flagged", true,
			fmt.Sprintf("KYT flagged transfer %s on %s from %s (%s)", txHash, chainCode, fromAddr, kytRes.Summary)
	case kytRes.Status != KYTStatusClean:
		return TransferStatusManualReview, "kyt_error", false,
			fmt.Sprintf("KYT fail-closed error on %s tx %s (%s)", chainCode, txHash, kytRes.Summary)
	case rcv.QuarantinedAt != nil:
		return TransferStatusManualReview, "address_quarantined", false,
			fmt.Sprintf("Transfer arrived on already-quarantined address %s (%s)", rcv.Address, txHash)
	case amountMicro == 0:
		return TransferStatusBelowMinimum, "below_minimum", false, ""
	case rcv.RetiredAt != nil:
		return TransferStatusManualReview, "address_retired", false, ""
	case orderRow != nil && orderRow.Status == OrderStatusOpen && orderExpired(*orderRow):
		return TransferStatusManualReview, "order_expired", false, ""
	case orderRow != nil && orderRow.Status == OrderStatusClosed:
		return TransferStatusManualReview, "order_closed", false,
			fmt.Sprintf("Late transfer arrived on closed order %s (%s)", orderRow.ID, txHash)
	case orderRow != nil && orderRow.Status == OrderStatusPaid:
		return TransferStatusManualReview, "order_already_paid", false,
			fmt.Sprintf("Additional transfer arrived on already-paid order %s (%s)", orderRow.ID, txHash)
	case rcv.OwnerKind == OwnerDepositAccount && amountMicro < a.MinDepositMicroUsd:
		return TransferStatusBelowMinimum, "below_minimum", false, ""
	default:
		return TransferStatusCredited, "", false, ""
	}
}

func applyCreditAndNotifyTx(txCtx context.Context, q *store.Queries, t store.Transfer, manuallyApproved bool, now string) error {
	if t.AmountMicroUsd == 0 {
		return nil
	}
	if t.OwnerKind == OwnerDepositAccount {
		da, err := q.GetDepositAccountByID(txCtx, t.OwnerID)
		if err != nil {
			return err
		}
		id, event := "evt_dep_"+t.ID, EventDepositCredited
		if t.Status == TransferStatusBelowMinimum {
			id, event = "evt_min_"+t.ID, EventDepositBelowMinimum
		}
		return enqueueWebhookEventTx(txCtx, q, t.AppID, id, event, DepositTransferEventData{
			TransferID:       t.ID,
			DepositAccountID: t.OwnerID,
			ExternalUserID:   da.ExternalUserID,
			Metadata:         kit.ParseMetadata(da.MetadataJson),
			Chain:            t.ChainCode,
			TokenSymbol:      t.TokenSymbol,
			TokenContract:    t.TokenContract,
			TxHash:           t.TxHash,
			LogIndex:         t.LogIndex,
			FromAddress:      kit.EIP55Checksum(t.FromAddress),
			ToAddress:        kit.EIP55Checksum(t.ToAddress),
			RawAmount:        t.RawAmount,
			AmountMicroUSD:   t.AmountMicroUsd,
			AmountUSD:        kit.FormatMicroUSD(t.AmountMicroUsd),
			KytStatus:        t.KytStatus,
			ManuallyApproved: manuallyApproved,
		})
	}

	if t.OwnerKind == OwnerPaymentOrder {
		before, err := q.GetPaymentOrderByID(txCtx, t.OwnerID)
		if err != nil {
			return err
		}
		ord, err := q.AddPaymentOrderPaidAmount(txCtx, store.AddPaymentOrderPaidAmountParams{Amount: t.AmountMicroUsd, PaidAt: &now, UpdatedAt: now, ID: t.OwnerID})
		if err != nil {
			return err
		}
		if before.Status != OrderStatusOpen {
			return nil
		}
		evID, evType := "evt_ord_p_"+t.ID, EventOrderPartial
		if ord.Status == OrderStatusPaid {
			evID, evType = "evt_ord_paid_"+ord.ID, EventOrderPaid
		}
		rem := max(ord.AmountMicroUsd-ord.PaidMicroUsd, 0)
		if ord.Status == OrderStatusPaid {
			rem = 0
		}
		return enqueueWebhookEventTx(txCtx, q, t.AppID, evID, evType, OrderEventData{
			OrderID:           ord.ID,
			ExternalOrderID:   ord.ExternalOrderID,
			Status:            ord.Status,
			Metadata:          kit.ParseMetadata(ord.MetadataJson),
			AmountMicroUSD:    ord.AmountMicroUsd,
			AmountUSD:         kit.FormatMicroUSD(ord.AmountMicroUsd),
			PaidMicroUSD:      ord.PaidMicroUsd,
			PaidUSD:           kit.FormatMicroUSD(ord.PaidMicroUsd),
			RemainingMicroUSD: rem,
			RemainingUSD:      kit.FormatMicroUSD(rem),
			TransferID:        t.ID,
			TxHash:            t.TxHash,
			Chain:             t.ChainCode,
			TokenSymbol:       t.TokenSymbol,
			ManuallyApproved:  manuallyApproved,
		})
	}
	return nil
}

func (s *Service) quarantineAndEmitTx(
	txCtx context.Context,
	q *store.Queries,
	a store.Application,
	rcv store.ReceiverAddress,
	quarantineReason, webhookReason, transferID string,
) error {
	autoRotate := rcv.OwnerKind == OwnerDepositAccount && a.AutoRotateOnQuarantine == 1
	rotatedAddr, err := s.quarantineAndRotateReceiver(txCtx, a.ID, a.AppHashHex, rcv.OwnerKind, rcv.OwnerID, rcv.ID, quarantineReason, transferID, autoRotate)
	if err != nil {
		return err
	}
	extUser := ""
	if rcv.OwnerKind == OwnerDepositAccount {
		if da, err := q.GetDepositAccountByID(txCtx, rcv.OwnerID); err == nil {
			extUser = da.ExternalUserID
		}
	}
	return enqueueWebhookEventTx(txCtx, q, a.ID, "evt_q_"+transferID, EventAddressQuarantined, AddressQuarantinedEventData{
		OwnerKind:          rcv.OwnerKind,
		OwnerID:            rcv.OwnerID,
		ExternalUserID:     extUser,
		QuarantinedAddress: kit.EIP55Checksum(rcv.Address),
		NewActiveAddress:   rotatedAddr,
		Reason:             webhookReason,
		TransferID:         transferID,
	})
}

func (s *Service) ListTransfers(ctx context.Context, status, chainCode, appID, query, cursor string, limit int) (TransferPageView, error) {
	if limit <= 0 || limit > 100 {
		limit = 30
	}
	var curAt, curID string
	if cursor != "" {
		if a, id, ok := store.DecodeCursor(cursor); ok {
			curAt, curID = a, id
		}
	}
	rows, err := s.store.Read(ctx).ListAdminTransfersCursor(ctx, store.ListAdminTransfersCursorParams{
		Status:    strings.ToLower(strings.TrimSpace(status)),
		ChainCode: strings.ToLower(strings.TrimSpace(chainCode)),
		AppID:     strings.TrimSpace(appID),
		Query:     strings.TrimSpace(query),
		CursorAt:  curAt,
		CursorID:  curID,
		LimitN:    int64(limit + 1),
	})
	if err != nil {
		return TransferPageView{}, err
	}
	hasMore := len(rows) > limit
	if hasMore {
		rows = rows[:limit]
	}
	var next string
	if hasMore && len(rows) > 0 {
		last := rows[len(rows)-1].Transfer
		next = store.EncodeCursor(last.CreatedAt, last.ID)
	}
	items := make([]TransferView, 0, len(rows))
	for _, r := range rows {
		item := toTransferView(r.Transfer)
		item.CanApprove = r.CanApprove == 1
		item.ClosedOrder = r.ClosedOrder == 1
		items = append(items, item)
	}
	return TransferPageView{Data: items, NextCursor: next, HasMore: hasMore}, nil
}

func (s *Service) ListPendingTransfers(ctx context.Context, appID string, limit int) ([]PendingTransferView, error) {
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	rows, err := s.store.Read(ctx).ListRecentPendingTransfers(ctx, store.ListRecentPendingTransfersParams{AppID: strings.TrimSpace(appID), LimitN: int64(limit)})
	if err != nil {
		return nil, err
	}
	return toPendingTransferViews(rows), nil
}

func (s *Service) ApproveTransfer(ctx context.Context, actor, clientIP, transferID, note string) (TransferView, error) {
	note = strings.TrimSpace(note)
	if note == "" {
		return TransferView{}, kit.BadRequest("missing_note", "Review note is required", "note")
	}
	var updated store.Transfer
	err := s.store.WithinTx(ctx, func(txCtx context.Context) error {
		q := s.store.Write(txCtx)
		t, err := q.GetTransferByID(txCtx, transferID)
		if err != nil {
			if store.IsNotFound(err) {
				return kit.NotFound("Transfer not found")
			}
			return err
		}
		if t.Status != TransferStatusManualReview {
			return kit.Conflict("invalid_transfer_state", "Only manual_review transfers can be approved")
		}
		if err := ensureChainActive(txCtx, q, t.ChainCode); err != nil {
			return err
		}
		r, err := q.GetReceiverAddressByID(txCtx, t.ReceiverID)
		if err != nil {
			return err
		}
		if t.KytStatus != KYTStatusClean || r.QuarantinedAt != nil {
			return kit.Conflict("review_blocked", "Only screened, clean transfers to non-quarantined addresses may be approved")
		}
		now := kit.NowUTC()
		if t.OwnerKind == OwnerPaymentOrder {
			o, err := q.GetPaymentOrderByID(txCtx, t.OwnerID)
			if err != nil {
				return err
			}
			if o.Status == OrderStatusOpen && o.PaidMicroUsd == 0 && orderExpired(o) {
				return kit.Conflict("expiry_pending", "Wait for order closure before reviewing a late payment")
			}
			if o.Status == OrderStatusClosed {
				return kit.Conflict("closed_order", "Choose fulfillment or treasury recovery for this closed order")
			}
		}
		n, err := q.ApproveManualTransfer(txCtx, store.ApproveManualTransferParams{
			ReviewedBy: actor,
			ReviewNote: note,
			CreditedAt: &now,
			UpdatedAt:  now,
			ID:         t.ID,
		})
		if err != nil || n == 0 {
			return kit.Conflict("invalid_transfer_state", "Transfer was already reviewed")
		}
		if err := applyCreditAndNotifyTx(txCtx, q, t, true, now); err != nil {
			return err
		}
		if err := s.store.AppendAudit(txCtx, actor, "transfers.approve", "transfer", t.ID, map[string]any{
			"note":       note,
			"kyt_status": t.KytStatus,
		}, clientIP); err != nil {
			return err
		}
		updated, err = q.GetTransferByID(txCtx, t.ID)
		return err
	})
	if err != nil {
		return TransferView{}, err
	}
	return toTransferView(updated), nil
}

func (s *Service) RejectTransfer(ctx context.Context, actor, clientIP, transferID, note string, quarantineAddr bool) (TransferView, error) {
	note = strings.TrimSpace(note)
	if note == "" {
		return TransferView{}, kit.BadRequest("missing_note", "Rejection note is required", "note")
	}
	var updated store.Transfer
	err := s.store.WithinTx(ctx, func(txCtx context.Context) error {
		q := s.store.Write(txCtx)
		t, err := q.GetTransferByID(txCtx, transferID)
		if err != nil {
			if store.IsNotFound(err) {
				return kit.NotFound("Transfer not found")
			}
			return err
		}
		if t.Status != TransferStatusManualReview {
			return kit.Conflict("invalid_transfer_state", "Only manual_review transfers can be rejected")
		}
		now := kit.NowUTC()
		if !quarantineAddr && t.OwnerKind == OwnerPaymentOrder && t.KytStatus == KYTStatusClean {
			o, err := q.GetPaymentOrderByID(txCtx, t.OwnerID)
			if err != nil {
				return err
			}
			if o.Status == OrderStatusClosed {
				return kit.Conflict("closed_order", "Choose treasury recovery or quarantine for this payment")
			}
		}
		n, err := q.RejectManualTransfer(txCtx, store.RejectManualTransferParams{
			ReviewedBy: actor,
			ReviewNote: note,
			UpdatedAt:  now,
			ID:         t.ID,
		})
		if err != nil || n == 0 {
			return kit.Conflict("invalid_transfer_state", "Transfer was already reviewed")
		}
		if quarantineAddr {
			rcv, err := q.GetReceiverAddressByID(txCtx, t.ReceiverID)
			if err != nil {
				return err
			}
			if rcv.QuarantinedAt == nil {
				a, err := q.GetApplicationByID(txCtx, t.AppID)
				if err != nil {
					return err
				}
				if err := s.quarantineAndEmitTx(txCtx, q, a, rcv, "rejected_transfer:"+note, "rejected_transfer", t.ID); err != nil {
					return err
				}
			}
		}
		if err := s.store.AppendAudit(txCtx, actor, "transfers.reject", "transfer", t.ID, map[string]any{
			"note":       note,
			"quarantine": quarantineAddr,
		}, clientIP); err != nil {
			return err
		}
		updated, err = q.GetTransferByID(txCtx, t.ID)
		return err
	})
	if err != nil {
		return TransferView{}, err
	}
	return toTransferView(updated), nil
}

func (s *Service) RecheckTransferKYT(ctx context.Context, actor, clientIP, transferID, note string) (TransferView, error) {
	t, err := s.store.Read(ctx).GetTransferByID(ctx, transferID)
	if err != nil {
		if store.IsNotFound(err) {
			return TransferView{}, kit.NotFound("Transfer not found")
		}
		return TransferView{}, err
	}
	if t.Status != TransferStatusManualReview || t.KytStatus != KYTStatusError {
		return TransferView{}, kit.Conflict("invalid_transfer_state", "Only manual_review transfers with kyt_status=error can be re-screened")
	}

	kytRes := s.screenAddress(ctx, t.ChainCode, t.FromAddress)
	cleanNote := strings.TrimSpace(note)
	if cleanNote == "" {
		cleanNote = "operator kyt recheck"
	}

	var updated store.Transfer
	err = s.store.WithinTx(ctx, func(txCtx context.Context) error {
		q := s.store.Write(txCtx)
		cur, err := q.GetTransferByID(txCtx, t.ID)
		if err != nil {
			return err
		}
		if cur.Status != TransferStatusManualReview || cur.KytStatus != KYTStatusError {
			return kit.Conflict("invalid_transfer_state", "Transfer state changed concurrently")
		}
		if err := ensureChainActive(txCtx, q, t.ChainCode); err != nil {
			return err
		}
		rcv, err := q.GetReceiverAddressByID(txCtx, cur.ReceiverID)
		if err != nil {
			return err
		}
		a, err := q.GetApplicationByID(txCtx, cur.AppID)
		if err != nil {
			return err
		}
		var orderRow *store.PaymentOrder
		if cur.OwnerKind == OwnerPaymentOrder {
			ord, err := q.GetPaymentOrderByID(txCtx, cur.OwnerID)
			if err != nil {
				return err
			}
			orderRow = &ord
		}

		nextStatus, nextReason, quarantineNow, _ := decideTransferOutcome(cur.ChainCode, cur.TxHash, cur.FromAddress, cur.AmountMicroUsd, kytRes, rcv, a, orderRow)
		now := kit.NowUTC()
		var creditedAt *string
		if nextStatus == TransferStatusCredited {
			creditedAt = &now
		}
		n, err := q.ResolveRecheckedTransfer(txCtx, store.ResolveRecheckedTransferParams{
			KytStatus:     kytRes.Status,
			KytSummary:    kytRes.Summary,
			KytDetailJson: kytRes.Detail,
			Status:        nextStatus,
			ManualReason:  nextReason,
			ReviewedBy:    actor,
			ReviewNote:    cleanNote,
			CreditedAt:    creditedAt,
			UpdatedAt:     now,
			ID:            cur.ID,
		})
		if err != nil || n == 0 {
			return kit.Conflict("invalid_transfer_state", "Transfer state changed concurrently")
		}
		updated, err = q.GetTransferByID(txCtx, cur.ID)
		if err != nil {
			return err
		}

		if quarantineNow {
			if err := s.quarantineAndEmitTx(txCtx, q, a, rcv, "kyt_flagged:"+kytRes.Summary, kytRes.Summary, cur.ID); err != nil {
				return err
			}
		} else if nextStatus == TransferStatusCredited || nextStatus == TransferStatusBelowMinimum {
			if err := applyCreditAndNotifyTx(txCtx, q, updated, false, now); err != nil {
				return err
			}
		}

		return s.store.AppendAudit(txCtx, actor, "transfers.recheck_kyt", "transfer", cur.ID, map[string]any{
			"kyt_status":  kytRes.Status,
			"kyt_summary": kytRes.Summary,
			"next_status": nextStatus,
			"note":        cleanNote,
		}, clientIP)
	})
	if err != nil {
		return TransferView{}, err
	}
	return toTransferView(updated), nil
}

func (s *Service) screenAddress(ctx context.Context, chainCode, address string) KYTResult {
	if s.kyt == nil || s.evm == nil {
		return KYTResult{Status: KYTStatusError, Summary: "kyt_provider_unconfigured", Detail: `{"error":"kyt unconfigured"}`}
	}
	spec, ok := s.evm.ChainSpec(chainCode)
	if !ok {
		return KYTResult{Status: KYTStatusError, Summary: "invalid_chain", Detail: `{"error":"invalid chain"}`}
	}
	res, err := s.kyt.CheckKYT(ctx, KYTRequest{ChainID: spec.ChainID, Chain: chainCode, Address: address})
	if err != nil {
		return KYTResult{Status: KYTStatusError, Summary: kit.RedactSensitive(err.Error()), Detail: "{}"}
	}
	return res
}

func (s *Service) CheckTx(ctx context.Context, appID, chainCode, txHash string) (CheckTxResult, error) {
	if appID == "" {
		return CheckTxResult{}, kit.NotFound("Application required")
	}
	return s.checkTx(ctx, appID, "", chainCode, txHash)
}

// CheckCheckoutTx always scopes the receipt to the order, including its historical addresses.
func (s *Service) CheckCheckoutTx(ctx context.Context, token, code, hash string) (PublicCheckoutView, error) {
	view, err := s.GetPublicCheckout(ctx, token)
	if err != nil {
		return view, err
	}
	if view.OrderID == "" {
		return view, kit.NotFound("Order required")
	}
	if _, err = s.checkTx(ctx, "", view.OrderID, code, hash); err != nil {
		return PublicCheckoutView{}, err
	}
	return s.GetPublicCheckout(ctx, token)
}

func (s *Service) checkTx(ctx context.Context, appID, orderID, chainCode, txHash string) (CheckTxResult, error) {
	if s.evm == nil {
		return CheckTxResult{}, kit.ServiceUnavailable("evm_unconfigured", "Chain scanner is unavailable", 30)
	}
	code := strings.ToLower(strings.TrimSpace(chainCode))
	spec, ok := s.evm.ChainSpec(code)
	if !ok {
		return CheckTxResult{}, kit.BadRequest("invalid_chain", "Unsupported EVM chain", "chain")
	}
	normHash, ok := kit.NormalizeHex32(txHash)
	if !ok {
		return CheckTxResult{}, kit.BadRequest("invalid_tx_hash", "tx_hash must be a 66-character 0x hex string", "tx_hash")
	}
	if !s.cfg.DevMode {
		ch, err := s.store.Read(ctx).GetEVMChain(ctx, code)
		if err != nil {
			return CheckTxResult{}, err
		}
		if ch.LastScanOkAt == nil || !s.cfg.IsChainPayable(code) {
			return CheckTxResult{}, kit.Conflict("chain_unavailable", "Network has not completed its initial scan")
		}
	}
	transfers, err := s.verifiedTransfers(ctx, spec, normHash)
	if err != nil {
		return CheckTxResult{}, err
	}
	var out CheckTxResult
	for _, tx := range transfers {
		rcv, err := s.store.Read(ctx).GetReceiverAddressByHex(ctx, strings.ToLower(tx.ToAddress))
		if store.IsNotFound(err) {
			continue
		}
		if err != nil {
			return out, err
		}
		if (appID != "" && rcv.AppID != appID) || (orderID != "" && (rcv.OwnerKind != OwnerPaymentOrder || rcv.OwnerID != orderID)) || (appID == "" && orderID == "") {
			continue
		}
		if tx.Confirmations < spec.MinConfirmations {
			result, err := s.observePending(ctx, spec, tx)
			if errors.Is(err, ErrRPCDisagreement) {
				return CheckTxResult{}, readRPCError(err)
			}
			if err != nil {
				return out, err
			}
			out.MatchedTransfers = append(out.MatchedTransfers, result.MatchedTransfers...)
			out.PendingTransfers = append(out.PendingTransfers, result.PendingTransfers...)
			continue
		}
		dep, err := s.IngestConfirmedTransfer(ctx, tx)
		if err != nil {
			return CheckTxResult{}, err
		}
		out.MatchedTransfers = append(out.MatchedTransfers, toTransferView(dep))
	}
	if len(out.MatchedTransfers) == 0 && len(out.PendingTransfers) == 0 {
		return CheckTxResult{}, kit.NotFound("No matching stablecoin transfer to a registered address was found in that transaction")
	}
	return out, nil
}

// CheckAddressKYT is the read-only utility endpoint (`POST /v1/kyt/check`).
func (s *Service) CheckAddressKYT(ctx context.Context, chainCode, address string) (KYTResult, error) {
	code := strings.ToLower(strings.TrimSpace(chainCode))
	if _, ok := s.evm.ChainSpec(code); !ok {
		return KYTResult{}, kit.BadRequest("invalid_chain", "Unsupported EVM chain", "chain")
	}
	normAddr, ok := kit.NormalizeAddress(address)
	if !ok {
		return KYTResult{}, kit.BadRequest("invalid_address", "Invalid 0x EVM address", "address")
	}
	return s.screenAddress(ctx, code, normAddr), nil
}

// VerifyOutboundTx is the read-only utility endpoint (`POST /v1/tx/verify`) with full dual-source RPC Quorum enforcement.
func (s *Service) VerifyOutboundTx(ctx context.Context, chainCode, txHash, expectedTo, expectedToken string, minMicroUSD int64) (VerifyOutboundTxResult, error) {
	if s.evm == nil {
		return VerifyOutboundTxResult{}, kit.ServiceUnavailable("evm_unconfigured", "EVM provider unavailable", 30)
	}
	code := strings.ToLower(strings.TrimSpace(chainCode))
	spec, ok := s.evm.ChainSpec(code)
	if !ok {
		return VerifyOutboundTxResult{}, kit.BadRequest("invalid_chain", "Unsupported EVM chain", "chain")
	}
	normHash, ok := kit.NormalizeHex32(txHash)
	if !ok {
		return VerifyOutboundTxResult{}, kit.BadRequest("invalid_tx_hash", "Invalid 0x tx hash", "tx_hash")
	}
	var expToNorm string
	if strings.TrimSpace(expectedTo) != "" {
		n, ok := kit.NormalizeAddress(expectedTo)
		if !ok {
			return VerifyOutboundTxResult{}, kit.BadRequest("invalid_expected_to", "Invalid expected_to address", "expected_to")
		}
		expToNorm = n
	}
	expTok := strings.ToUpper(strings.TrimSpace(expectedToken))

	txs, err := s.verifiedTransfers(ctx, spec, normHash)
	if err != nil {
		return VerifyOutboundTxResult{}, err
	}
	var matched []OnChainTransfer
	var maxConf int64
	for _, tx := range txs {
		if tx.Confirmations > maxConf {
			maxConf = tx.Confirmations
		}
		if expToNorm != "" && !strings.EqualFold(tx.ToAddress, expToNorm) {
			continue
		}
		if expTok != "" && !strings.EqualFold(tx.TokenSymbol, expTok) {
			continue
		}
		if minMicroUSD > 0 && tx.AmountMicroUSD < minMicroUSD {
			continue
		}
		matched = append(matched, tx)
	}

	verified := len(matched) > 0 && maxConf >= spec.MinConfirmations
	return VerifyOutboundTxResult{
		Verified:      verified,
		Chain:         code,
		TxHash:        normHash,
		Confirmations: maxConf,
		MinRequired:   spec.MinConfirmations,
		Transfers:     matched,
	}, nil
}

func (s *Service) verifiedTransfers(ctx context.Context, spec EVMChainSpec, hash string) ([]OnChainTransfer, error) {
	row, err := s.store.Read(ctx).GetEVMChain(ctx, spec.Code)
	if err != nil {
		return nil, err
	}
	if halted(row) || len(s.cfg.RPCURLsForChain(spec.Code)) < 2 {
		return nil, kit.Conflict("chain_unavailable", "Network unavailable")
	}
	txs, err := s.evm.Transfers(ctx, spec, hash)
	if err != nil {
		return nil, readRPCError(err)
	}
	return txs, nil
}
