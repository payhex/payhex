package gateway

import (
	"context"
	"fmt"
	"strings"

	"github.com/payhex/payhex/backend/internal/kit"
	"github.com/payhex/payhex/backend/internal/store"
)

// provisionActiveReceiver lazily computes and stores a unique CREATE2 receiver address bound to appHashHex.
func (s *Service) provisionActiveReceiver(ctx context.Context, appID, appHashHex, ownerKind, ownerID string) (string, string, error) {
	dep, ok := s.cfg.CanonicalDeployment()
	if !ok {
		return "", "", kit.ServiceUnavailable("deployment_unconfigured", "Payment contract deployment manifest is not configured", 60)
	}
	if s.evm == nil {
		return "", "", kit.ServiceUnavailable("evm_unconfigured", "Chain provider is not configured", 60)
	}

	var outID, outAddr string
	err := s.store.WithinTx(ctx, func(txCtx context.Context) error {
		q := s.store.Write(txCtx)
		if existing, err := q.GetActiveReceiverByOwner(txCtx, store.GetActiveReceiverByOwnerParams{
			OwnerKind: ownerKind,
			OwnerID:   ownerID,
		}); err == nil {
			outID = existing.ID
			outAddr = kit.EIP55Checksum(existing.Address)
			return nil
		} else if !store.IsNotFound(err) {
			return err
		}

		saltHex, err := kit.RandomHex32()
		if err != nil {
			return err
		}
		predicted, err := s.evm.PredictReceiverAddress(dep.ReceiverDeployer, dep.ReceiverImplementation, appHashHex, saltHex)
		if err != nil {
			return fmt.Errorf("predict create2 receiver: %w", err)
		}
		normAddr, ok := kit.NormalizeAddress(predicted)
		if !ok {
			return fmt.Errorf("invalid predicted address %q", predicted)
		}
		now := kit.NowUTC()
		id := kit.NewID("rcv")
		if err := q.CreateReceiverAddress(txCtx, store.CreateReceiverAddressParams{
			ID:        id,
			AppID:     appID,
			OwnerKind: ownerKind,
			OwnerID:   ownerID,
			SaltHex:   saltHex,
			Address:   normAddr,
			CreatedAt: now,
			UpdatedAt: now,
		}); err != nil {
			return err
		}
		outID = id
		outAddr = kit.EIP55Checksum(normAddr)
		return nil
	})
	return outID, outAddr, err
}

// quarantineAndRotateReceiver permanently isolates receiverID and optionally provisions a fresh replacement address.
func (s *Service) quarantineAndRotateReceiver(
	ctx context.Context,
	appID, appHashHex, ownerKind, ownerID, receiverID, reason, transferID string,
	autoRotate bool,
) (string, error) {
	now := kit.NowUTC()
	var newAddr string
	err := s.store.WithinTx(ctx, func(txCtx context.Context) error {
		q := s.store.Write(txCtx)
		if err := q.QuarantineReceiverAddress(txCtx, store.QuarantineReceiverAddressParams{
			QuarantinedAt:        &now,
			QuarantineTransferID: transferID,
			QuarantineReason:     strings.TrimSpace(reason),
			UpdatedAt:            now,
			ID:                   receiverID,
		}); err != nil {
			return err
		}
		if !autoRotate {
			return nil
		}
		_, addr, err := s.provisionActiveReceiver(txCtx, appID, appHashHex, ownerKind, ownerID)
		if err != nil {
			return err
		}
		newAddr = addr
		return nil
	})
	return newAddr, err
}

func toReceiverView(r store.ReceiverAddress) ReceiverAddressView {
	return ReceiverAddressView{
		ID:            r.ID,
		AppID:         r.AppID,
		OwnerKind:     r.OwnerKind,
		OwnerID:       r.OwnerID,
		Address:       kit.EIP55Checksum(r.Address),
		QuarantinedAt: r.QuarantinedAt, RetiredAt: r.RetiredAt,
		QuarantineReason: r.QuarantineReason,
		CreatedAt:        r.CreatedAt,
		UpdatedAt:        r.UpdatedAt,
	}
}

func (s *Service) AdminRotateReceiver(ctx context.Context, actor, clientIP, receiverID, reason string) (ReceiverAddressView, string, error) {
	r, err := s.store.Read(ctx).GetReceiverAddressByID(ctx, receiverID)
	if err != nil {
		if store.IsNotFound(err) {
			return ReceiverAddressView{}, "", kit.NotFound("Receiver address not found")
		}
		return ReceiverAddressView{}, "", err
	}
	a, err := s.store.Read(ctx).GetApplicationByID(ctx, r.AppID)
	if err != nil {
		return ReceiverAddressView{}, "", err
	}
	cleanReason := strings.TrimSpace(reason)
	if cleanReason == "" {
		cleanReason = "admin_rotated"
	}
	var newAddr string
	err = s.store.WithinTx(ctx, func(txCtx context.Context) error {
		q := s.store.Write(txCtx)
		if r.OwnerKind != OwnerDepositAccount || r.QuarantinedAt == nil {
			return kit.Conflict("invalid_receiver", "Only isolated deposit accounts can receive a replacement")
		}
		_, e := q.GetActiveReceiverByOwner(txCtx, store.GetActiveReceiverByOwnerParams{OwnerKind: r.OwnerKind, OwnerID: r.OwnerID})
		if e == nil {
			return kit.Conflict("already_replaced", "An active address already exists")
		}
		if !store.IsNotFound(e) {
			return e
		}
		var rErr error
		newAddr, rErr = s.rotateReceiver(txCtx, a, r.OwnerKind, r.OwnerID, r.ID)
		if rErr != nil {
			return rErr
		}
		return s.store.AppendAudit(txCtx, actor, "receivers.rotate", "receiver_address", r.ID, map[string]any{
			"old_address": r.Address,
			"new_address": strings.ToLower(newAddr),
			"reason":      cleanReason,
		}, clientIP)
	})
	if err != nil {
		return ReceiverAddressView{}, "", err
	}
	updated, err := s.store.Read(ctx).GetReceiverAddressByID(ctx, r.ID)
	return toReceiverView(updated), newAddr, err
}

func (s *Service) rotateReceiver(ctx context.Context, a store.Application, kind, ownerID, id string) (string, error) {
	if err := s.requireCollection(ctx); err != nil {
		return "", err
	}
	q := s.store.Write(ctx)
	if kind == OwnerPaymentOrder {
		order, err := q.GetPaymentOrderByID(ctx, ownerID)
		if err != nil {
			return "", err
		}
		if order.Status != OrderStatusOpen || orderExpired(order) {
			return "", kit.Conflict("order_inactive", "Order is no longer payable")
		}
	}
	if id != "" {
		r, err := q.GetReceiverAddressByID(ctx, id)
		if err != nil {
			return "", err
		}
		if r.QuarantinedAt == nil {
			now := kit.NowUTC()
			n, err := q.RetireReceiverAddress(ctx, store.RetireReceiverAddressParams{ID: id, RetiredAt: &now, UpdatedAt: now})
			if err != nil {
				return "", err
			}
			if n != 1 {
				return "", kit.Conflict("already_rotated", "Receiver already retired")
			}
		}
	}
	_, address, err := s.provisionActiveReceiver(ctx, a.ID, a.AppHashHex, kind, ownerID)
	return address, err
}

type QuarantinePage struct {
	Data       []QuarantinedReceiverView `json:"data"`
	Total      int64                     `json:"total"`
	NextCursor string                    `json:"next_cursor,omitempty"`
}

func (s *Service) ListQuarantinedReceivers(ctx context.Context, appID string, cursor string, limit int) (QuarantinePage, error) {
	appID = strings.TrimSpace(appID)
	var page QuarantinePage
	if limit <= 0 || limit > 100 {
		limit = 30
	}
	at, id, _ := store.DecodeCursor(cursor)
	q := s.store.Read(ctx)
	total, err := q.CountQuarantinedReceivers(ctx, appID)
	if err != nil {
		return page, err
	}
	page.Total = total
	rows, err := q.ListQuarantinedReceivers(ctx, store.ListQuarantinedReceiversParams{AppID: appID, CursorTime: at, CursorID: &id, LimitN: int64(limit + 1)})
	if err != nil {
		return page, err
	}
	if len(rows) > limit {
		rows = rows[:limit]
		last := rows[limit-1]
		page.NextCursor = store.EncodeCursor(*last.QuarantinedAt, last.ID)
	}
	out := make([]QuarantinedReceiverView, 0, len(rows))
	for _, r := range rows {
		qAt := ""
		if r.QuarantinedAt != nil {
			qAt = *r.QuarantinedAt
		}
		out = append(out, QuarantinedReceiverView{CanReplace: r.CanReplace == 1,
			ID:               r.ID,
			AppID:            r.AppID,
			AppName:          r.AppName,
			OwnerKind:        r.OwnerKind,
			OwnerID:          r.OwnerID,
			Address:          kit.EIP55Checksum(r.Address),
			QuarantineReason: r.QuarantineReason,
			QuarantinedAt:    qAt,
			CreatedAt:        r.CreatedAt,
		})
	}
	page.Data = out
	return page, nil
}

// VerifyDeploymentConsistency checks all issued addresses in bounded pages, without RPC.
func (s *Service) VerifyDeploymentConsistency(ctx context.Context) error {
	dep, ok := s.cfg.CanonicalDeployment()
	if !ok || s.evm == nil {
		return fmt.Errorf("receiver deployment unavailable")
	}
	var after string
	for {
		rows, err := s.store.Read(ctx).ListReceiverDerivations(ctx, after)
		if err != nil || len(rows) == 0 {
			return err
		}
		for _, r := range rows {
			if !strings.EqualFold(kit.AppHashHex(r.AppID), r.AppHashHex) {
				return fmt.Errorf("application hash mismatch for %s", r.AppID)
			}
			predicted, err := s.evm.PredictReceiverAddress(dep.ReceiverDeployer, dep.ReceiverImplementation, r.AppHashHex, r.SaltHex)
			if err != nil {
				return fmt.Errorf("derive receiver %s: %w", r.ID, err)
			}
			if !strings.EqualFold(predicted, r.Address) {
				return fmt.Errorf("deployment mismatch for %s: expected %s, stored %s", r.ID, predicted, r.Address)
			}
		}
		after = rows[len(rows)-1].ID
	}
}
