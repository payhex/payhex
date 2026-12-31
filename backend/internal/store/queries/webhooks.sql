-- name: EnqueueWebhookDelivery :exec
INSERT INTO webhook_deliveries (
    id, app_id, event_id, event_type, payload_json,
    attempts, next_attempt_at, last_http_status, last_error, status, created_at, updated_at
) VALUES (?, ?, ?, ?, ?, 0, ?, 0, '', 'pending', ?, ?)
ON CONFLICT(event_id) DO NOTHING;

-- name: ListDueWebhooksFair :many
WITH ranked AS (
    SELECT
        w.*,
        ROW_NUMBER() OVER (PARTITION BY w.app_id ORDER BY w.next_attempt_at ASC, w.created_at ASC) AS rn
    FROM webhook_deliveries w
    WHERE w.status = 'pending' AND w.next_attempt_at <= ?
)
SELECT
    id, app_id, event_id, event_type, payload_json,
    attempts, next_attempt_at, last_http_status, last_error, status, created_at, updated_at
FROM ranked
WHERE rn <= 5
ORDER BY next_attempt_at ASC, created_at ASC
LIMIT ?;

-- name: MarkWebhookDelivered :exec
UPDATE webhook_deliveries
SET status = 'delivered', attempts = attempts + 1, last_http_status = ?, last_error = '', updated_at = ?
WHERE id = ? AND status = 'pending';

-- name: MarkWebhookRetry :exec
UPDATE webhook_deliveries
SET attempts = attempts + 1, next_attempt_at = ?, last_http_status = ?, last_error = ?, status = ?, updated_at = ?
WHERE id = ? AND status = 'pending';

-- name: ReplayWebhookDelivery :execrows
UPDATE webhook_deliveries
SET status = 'pending', attempts = 0, next_attempt_at = ?, last_error = '', updated_at = ?
WHERE id = ?;

-- name: ListWebhookDeliveriesCursor :many
SELECT * FROM webhook_deliveries
WHERE (CAST(sqlc.arg(delivery_id) AS TEXT) = '' OR id = CAST(sqlc.arg(delivery_id) AS TEXT))
  AND (CAST(sqlc.arg(app_id) AS TEXT) = '' OR app_id = CAST(sqlc.arg(app_id) AS TEXT))
  AND (CAST(sqlc.arg(status) AS TEXT) = '' OR status = CAST(sqlc.arg(status) AS TEXT))
  AND (CAST(sqlc.arg(event_type) AS TEXT) = '' OR event_type = CAST(sqlc.arg(event_type) AS TEXT))
  AND (CAST(sqlc.arg(cursor_at) AS TEXT) = '' OR created_at < CAST(sqlc.arg(cursor_at) AS TEXT) OR (created_at = CAST(sqlc.arg(cursor_at) AS TEXT) AND id < CAST(sqlc.arg(cursor_id) AS TEXT)))
ORDER BY created_at DESC, id DESC
LIMIT sqlc.arg(limit_n);
