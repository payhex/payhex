package gateway

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/payhex/payhex/backend/internal/kit"
	"github.com/payhex/payhex/backend/internal/store"
)

const maxWebhookAttempts = 12

// DispatchDueWebhooks sends up to 25 due webhooks fairly (max 5 per app per tick) with
// zero-downtime dual-secret Standard Webhooks signing during 24h rotation grace windows.
func (s *Service) DispatchDueWebhooks(ctx context.Context) error {
	if s.webhooks == nil {
		return nil
	}
	now := kit.NowUTC()
	rows, err := s.store.Read(ctx).ListDueWebhooksFair(ctx, store.ListDueWebhooksFairParams{
		NextAttemptAt: now,
		Limit:         25,
	})
	if err != nil || len(rows) == 0 {
		return err
	}

	appCache := make(map[string]store.Application)
	for _, row := range rows {
		a, ok := appCache[row.AppID]
		if !ok {
			loaded, err := s.store.Read(ctx).GetApplicationByID(ctx, row.AppID)
			if err != nil {
				return err
			}
			appCache[row.AppID] = loaded
			a = loaded
		}
		if strings.TrimSpace(a.WebhookUrl) == "" || strings.TrimSpace(a.WebhookSecretEnc) == "" {
			if err := s.store.Write(ctx).MarkWebhookRetry(ctx, store.MarkWebhookRetryParams{
				NextAttemptAt:  now,
				LastHttpStatus: 0,
				LastError:      "webhook_url_not_configured",
				Status:         "exhausted",
				UpdatedAt:      kit.NowUTC(),
				ID:             row.ID,
			}); err != nil {
				return err
			}
			continue
		}
		primarySec, prevSec, err := s.resolveSigningSecrets(a)
		if err != nil {
			if err := s.recordWebhookFailure(ctx, row, 0, "invalid webhook signing credentials"); err != nil {
				return err
			}
			continue
		}
		statusCode, err := s.webhooks.Deliver(ctx, a.WebhookUrl, primarySec, prevSec, row.EventID, row.PayloadJson)
		if err == nil {
			if err := s.store.Write(ctx).MarkWebhookDelivered(ctx, store.MarkWebhookDeliveredParams{
				LastHttpStatus: int64(statusCode),
				UpdatedAt:      kit.NowUTC(),
				ID:             row.ID,
			}); err != nil {
				return err
			}
			continue
		}
		if err := s.recordWebhookFailure(ctx, row, statusCode, kit.RedactSensitive(err.Error())); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) recordWebhookFailure(ctx context.Context, row store.ListDueWebhooksFairRow, statusCode int, errMsg string) error {
	nextAttempt := row.Attempts + 1
	status := "pending"
	delay := min(30*time.Second<<min(row.Attempts, 8), 2*time.Hour)
	nextAt := time.Now().UTC().Add(delay).Format(time.RFC3339)
	if nextAttempt >= maxWebhookAttempts {
		status = "exhausted"
		if s.alerter != nil {
			s.alerter.Notify(ctx, "p2", "Webhook delivery exhausted",
				fmt.Sprintf("app=%s event=%s (%s) failed %d times: %s", row.AppID, row.EventID, row.EventType, nextAttempt, errMsg))
		}
	}
	return s.store.Write(ctx).MarkWebhookRetry(ctx, store.MarkWebhookRetryParams{
		NextAttemptAt:  nextAt,
		LastHttpStatus: int64(statusCode),
		LastError:      errMsg,
		Status:         status,
		UpdatedAt:      kit.NowUTC(),
		ID:             row.ID,
	})
}

func (s *Service) ListWebhookDeliveries(ctx context.Context, appID, status, eventType, deliveryID, cursor string, limit int) (WebhookDeliveryPageView, error) {
	if limit <= 0 || limit > 100 {
		limit = 30
	}
	var curAt, curID string
	if cursor != "" {
		if a, id, ok := store.DecodeCursor(cursor); ok {
			curAt, curID = a, id
		}
	}
	rows, err := s.store.Read(ctx).ListWebhookDeliveriesCursor(ctx, store.ListWebhookDeliveriesCursorParams{
		DeliveryID: strings.TrimSpace(deliveryID),
		AppID:      strings.TrimSpace(appID),
		Status:     strings.ToLower(strings.TrimSpace(status)),
		EventType:  strings.TrimSpace(eventType),
		CursorAt:   curAt,
		CursorID:   curID,
		LimitN:     int64(limit + 1),
	})
	if err != nil {
		return WebhookDeliveryPageView{}, err
	}
	hasMore := len(rows) > limit
	if hasMore {
		rows = rows[:limit]
	}
	var next string
	if hasMore && len(rows) > 0 {
		last := rows[len(rows)-1]
		next = store.EncodeCursor(last.CreatedAt, last.ID)
	}
	out := make([]WebhookDeliveryView, 0, len(rows))
	for _, r := range rows {
		out = append(out, WebhookDeliveryView{
			ID:             r.ID,
			AppID:          r.AppID,
			EventID:        r.EventID,
			EventType:      r.EventType,
			PayloadJSON:    r.PayloadJson,
			Attempts:       r.Attempts,
			NextAttemptAt:  r.NextAttemptAt,
			LastHTTPStatus: r.LastHttpStatus,
			LastError:      r.LastError,
			Status:         r.Status,
			CreatedAt:      r.CreatedAt,
			UpdatedAt:      r.UpdatedAt,
		})
	}
	return WebhookDeliveryPageView{Data: out, NextCursor: next, HasMore: hasMore}, nil
}

func (s *Service) ReplayWebhookDelivery(ctx context.Context, actor, clientIP, deliveryID string) error {
	now := kit.NowUTC()
	return s.store.WithinTx(ctx, func(txCtx context.Context) error {
		n, err := s.store.Write(txCtx).ReplayWebhookDelivery(txCtx, store.ReplayWebhookDeliveryParams{
			NextAttemptAt: now,
			UpdatedAt:     now,
			ID:            deliveryID,
		})
		if err != nil {
			return err
		}
		if n == 0 {
			return kit.NotFound("Webhook delivery not found")
		}
		return s.store.AppendAudit(txCtx, actor, "webhooks.replay", "webhook_delivery", deliveryID, nil, clientIP)
	})
}

func (s *Service) SendTestWebhook(ctx context.Context, actor, clientIP, appID string) (TestWebhookResult, error) {
	if s.webhooks == nil {
		return TestWebhookResult{}, kit.ServiceUnavailable("deliverer_unconfigured", "Webhook deliverer unavailable", 30)
	}
	a, err := s.store.Read(ctx).GetApplicationByID(ctx, appID)
	if err != nil {
		if store.IsNotFound(err) {
			return TestWebhookResult{}, kit.NotFound("Application not found")
		}
		return TestWebhookResult{}, err
	}
	target := strings.TrimSpace(a.WebhookUrl)
	if target == "" {
		return TestWebhookResult{}, kit.BadRequest("webhook_url_empty", "Application has no webhook_url configured", "webhook_url")
	}
	primarySec, prevSec, err := s.resolveSigningSecrets(a)
	if err != nil {
		return TestWebhookResult{}, fmt.Errorf("decrypt webhook secret: %w", err)
	}
	eventID := "evt_test_" + kit.NewID("wh")
	payload, _ := json.Marshal(WebhookEnvelope[WebhookTestEventData]{
		Type:      EventWebhookTest,
		Timestamp: kit.NowUTC(),
		Data: WebhookTestEventData{
			AppID:   a.ID,
			Message: "PayHex Standard Webhooks connectivity test",
		},
	})
	start := time.Now()
	code, dErr := s.webhooks.Deliver(ctx, target, primarySec, prevSec, eventID, string(payload))
	elapsed := time.Since(start).Milliseconds()

	res := TestWebhookResult{
		OK:         dErr == nil,
		EventID:    eventID,
		TargetURL:  target,
		StatusCode: code,
		LatencyMS:  elapsed,
	}
	if dErr != nil {
		res.Error = kit.RedactSensitive(dErr.Error())
	}
	_ = s.store.AppendAudit(ctx, actor, "apps.test_webhook", "application", a.ID, map[string]any{
		"ok":          res.OK,
		"status_code": res.StatusCode,
		"latency_ms":  res.LatencyMS,
	}, clientIP)
	return res, nil
}
