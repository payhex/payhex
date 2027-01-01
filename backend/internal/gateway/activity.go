package gateway

import (
	"context"
	"encoding/json"
	"slices"
	"strings"

	"github.com/payhex/payhex/backend/internal/kit"
	"github.com/payhex/payhex/backend/internal/store"
)

// TransferActivityView is admin-only. A successful delivery records an HTTP
// acknowledgement, never a claim about downstream fulfillment.
type TransferActivityView struct {
	Transfer      TransferView           `json:"transfer"`
	Reviews       []ReviewActivity       `json:"reviews"`
	Notifications []NotificationActivity `json:"notifications"`
}
type ReviewActivity struct {
	ID        string `json:"id"`
	Action    string `json:"action"`
	Actor     string `json:"actor"`
	CreatedAt string `json:"created_at"`
}
type NotificationActivity struct {
	ID             string `json:"id"`
	EventID        string `json:"event_id"`
	EventType      string `json:"event_type"`
	OrderLevel     bool   `json:"order_level"`
	Status         string `json:"status"`
	Attempts       int64  `json:"attempts"`
	LastHTTPStatus int64  `json:"last_http_status"`
	UpdatedAt      string `json:"updated_at"`
}

func (s *Service) TransferActivity(ctx context.Context, appID, id string) (TransferActivityView, error) {
	var out TransferActivityView
	appID = strings.TrimSpace(appID)
	id = strings.TrimSpace(id)
	q := s.store.Read(ctx)
	row, err := q.GetAdminTransfer(ctx, id)
	if store.IsNotFound(err) || (err == nil && appID != "" && row.Transfer.AppID != appID) {
		return out, kit.NotFound("Transfer not found")
	}
	if err != nil {
		return out, err
	}
	t := row.Transfer
	out.Transfer = toTransferView(t)
	out.Transfer.ClosedOrder = row.ClosedOrder == 1
	out.Transfer.CanApprove = row.CanApprove == 1
	orderID := ""
	if t.OwnerKind == OwnerPaymentOrder {
		orderID = t.OwnerID
	}
	reviews, err := q.TransferReviews(ctx, store.TransferReviewsParams{TransferID: id, OrderID: orderID})
	if err != nil {
		return out, err
	}
	out.Reviews = make([]ReviewActivity, 0, len(reviews))
	for _, r := range reviews {
		if r.Action == "orders.fulfill" || r.Action == "orders.recover" {
			var detail struct {
				Transfers []string `json:"transfers"`
			}
			if json.Unmarshal([]byte(r.DetailJson), &detail) != nil || !slices.Contains(detail.Transfers, id) {
				continue
			}
		} else if r.Action == "orders.force_mark_paid" && t.Status != TransferStatusCredited {
			continue
		}
		out.Reviews = append(out.Reviews, ReviewActivity{ID: r.ID, Action: r.Action, Actor: r.Actor, CreatedAt: r.CreatedAt})
	}
	notifications, err := q.TransferNotifications(ctx, store.TransferNotificationsParams{TransferID: id, AppID: t.AppID, OrderID: orderID})
	if err != nil {
		return out, err
	}
	out.Notifications = make([]NotificationActivity, 0, len(notifications))
	for _, n := range notifications {
		out.Notifications = append(out.Notifications, NotificationActivity{
			ID: n.ID, EventID: n.EventID, EventType: n.EventType, OrderLevel: n.EventType == EventOrderPaid || n.EventType == EventOrderExpired,
			Status: n.Status, Attempts: n.Attempts, LastHTTPStatus: n.LastHttpStatus, UpdatedAt: n.UpdatedAt,
		})
	}
	return out, nil
}

func (s *Service) ReviewQueue(ctx context.Context, appID, reason string, minAmount, maxAmount int64, cursor string, limit int) (TransferPageView, error) {
	var out TransferPageView
	if minAmount < 0 || maxAmount < 0 || (maxAmount > 0 && maxAmount < minAmount) {
		return out, kit.BadRequest("invalid_range", "Invalid review amount range")
	}
	if limit <= 0 || limit > 100 {
		limit = 30
	}
	at, id, _ := store.DecodeCursor(cursor)
	rows, err := s.store.Read(ctx).ListReviewQueue(ctx, store.ListReviewQueueParams{
		AppID: strings.TrimSpace(appID), Reason: strings.TrimSpace(reason), MinAmount: minAmount, MaxAmount: maxAmount, CursorAt: at, CursorID: id, LimitN: int64(limit + 1),
	})
	if err != nil {
		return out, err
	}
	out.HasMore = len(rows) > limit
	if out.HasMore {
		rows = rows[:limit]
		last := rows[limit-1].Transfer
		out.NextCursor = store.EncodeCursor(last.CreatedAt, last.ID)
	}
	out.Data = make([]TransferView, 0, len(rows))
	for _, r := range rows {
		v := toTransferView(r.Transfer)
		v.CanApprove = r.CanApprove == 1
		v.ClosedOrder = r.ClosedOrder == 1
		out.Data = append(out.Data, v)
	}
	return out, nil
}
