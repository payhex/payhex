-- name: CreateDepositAccount :exec
INSERT INTO deposit_accounts (id, app_id, external_user_id, metadata_json, created_at, updated_at)
VALUES (?, ?, ?, ?, ?, ?);

-- name: GetDepositAccountByID :one
SELECT * FROM deposit_accounts WHERE id = ?;

-- name: GetDepositAccountByExternalUser :one
SELECT * FROM deposit_accounts WHERE app_id = ? AND external_user_id = ?;

-- name: ListDepositAccountsAdminCursor :many
SELECT
    d.id,
    d.app_id,
    a.name AS app_name,
    d.external_user_id,
    d.metadata_json,
    CAST(COALESCE((SELECT r.address FROM receiver_addresses r WHERE r.owner_kind = 'deposit_account' AND r.owner_id = d.id AND r.quarantined_at IS NULL AND r.retired_at IS NULL LIMIT 1), '') AS TEXT) AS active_address,
    (SELECT COUNT(*) FROM receiver_addresses r2 WHERE r2.owner_kind = 'deposit_account' AND r2.owner_id = d.id AND r2.quarantined_at IS NOT NULL) AS quarantined_count,
    CAST(COALESCE((SELECT SUM(t.amount_micro_usd) FROM transfers t WHERE t.owner_kind = 'deposit_account' AND t.owner_id = d.id AND t.status = 'credited'), 0) AS INTEGER) AS credited_micro_usd,
    d.created_at,
    d.updated_at
FROM deposit_accounts d
JOIN applications a ON a.id = d.app_id
WHERE (CAST(sqlc.arg(app_id) AS TEXT) = '' OR d.app_id = CAST(sqlc.arg(app_id) AS TEXT))
  AND (CAST(sqlc.arg(query) AS TEXT) = ''
       OR d.id LIKE '%' || CAST(sqlc.arg(query) AS TEXT) || '%'
       OR d.external_user_id LIKE '%' || CAST(sqlc.arg(query) AS TEXT) || '%'
       OR EXISTS (SELECT 1 FROM receiver_addresses rs WHERE rs.owner_kind = 'deposit_account' AND rs.owner_id = d.id AND rs.address LIKE '%' || CAST(sqlc.arg(query) AS TEXT) || '%'))
  AND (CAST(sqlc.arg(cursor_at) AS TEXT) = '' OR d.created_at < CAST(sqlc.arg(cursor_at) AS TEXT) OR (d.created_at = CAST(sqlc.arg(cursor_at) AS TEXT) AND d.id < CAST(sqlc.arg(cursor_id) AS TEXT)))
ORDER BY d.created_at DESC, d.id DESC
LIMIT sqlc.arg(limit_n);

-- name: CreatePaymentLink :exec
INSERT INTO payment_links (
    id, app_id, slug, title, description, amount_micro_usd,
    collect_email, collect_note, redirect_url, expires_minutes, active, created_at, updated_at
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: GetPaymentLinkByID :one
SELECT * FROM payment_links WHERE id = ?;

-- name: GetPaymentLinkBySlug :one
SELECT * FROM payment_links WHERE slug = ?;

-- name: ListPaymentLinks :many
SELECT * FROM payment_links
WHERE (CAST(sqlc.arg(app_id) AS TEXT) = '' OR app_id = CAST(sqlc.arg(app_id) AS TEXT))
ORDER BY created_at DESC
LIMIT sqlc.arg(limit_n);

-- name: UpdatePaymentLinkActive :execrows
UPDATE payment_links SET active = ?, updated_at = ? WHERE id = ?;

-- name: CreatePaymentOrder :exec
INSERT INTO payment_orders (
    id, app_id, external_order_id, public_token, payment_link_id,
    payer_email, payer_note, metadata_json, amount_micro_usd, paid_micro_usd,
    tolerance_micro_usd, redirect_url, expires_at, status, paid_at, created_at, updated_at
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, 0, ?, ?, ?, 'open', NULL, ?, ?);

-- name: GetPaymentOrderByID :one
SELECT * FROM payment_orders WHERE id = ?;

-- name: GetPaymentOrderByExternalID :one
SELECT * FROM payment_orders WHERE app_id = ? AND external_order_id = ?;

-- name: GetPaymentOrderByPublicToken :one
SELECT * FROM payment_orders WHERE public_token = ?;

-- name: ListPaymentOrdersCursor :many
SELECT * FROM payment_orders
WHERE (CAST(sqlc.arg(app_id) AS TEXT) = '' OR app_id = CAST(sqlc.arg(app_id) AS TEXT))
  AND (CAST(sqlc.arg(status) AS TEXT) = '' OR status = CAST(sqlc.arg(status) AS TEXT))
  AND (CAST(sqlc.arg(query) AS TEXT) = ''
       OR id LIKE '%' || CAST(sqlc.arg(query) AS TEXT) || '%'
       OR external_order_id LIKE '%' || CAST(sqlc.arg(query) AS TEXT) || '%'
       OR payer_email LIKE '%' || CAST(sqlc.arg(query) AS TEXT) || '%'
       OR EXISTS (SELECT 1 FROM receiver_addresses rs WHERE rs.owner_kind = 'payment_order' AND rs.owner_id = payment_orders.id AND rs.address LIKE '%' || CAST(sqlc.arg(query) AS TEXT) || '%'))
  AND (CAST(sqlc.arg(cursor_at) AS TEXT) = '' OR created_at < CAST(sqlc.arg(cursor_at) AS TEXT) OR (created_at = CAST(sqlc.arg(cursor_at) AS TEXT) AND id < CAST(sqlc.arg(cursor_id) AS TEXT)))
ORDER BY created_at DESC, id DESC
LIMIT sqlc.arg(limit_n);

-- name: AddPaymentOrderPaidAmount :one
UPDATE payment_orders
SET paid_micro_usd = paid_micro_usd + sqlc.arg(amount),
    status = CASE
        WHEN status = 'open' AND paid_micro_usd + sqlc.arg(amount) >= amount_micro_usd - tolerance_micro_usd THEN 'paid'
        ELSE status
    END,
    paid_at = CASE
        WHEN status = 'open' AND paid_micro_usd + sqlc.arg(amount) >= amount_micro_usd - tolerance_micro_usd AND paid_at IS NULL THEN sqlc.narg(paid_at)
        ELSE paid_at
    END,
    updated_at = sqlc.arg(updated_at)
WHERE id = sqlc.arg(id) AND status <> 'closed' RETURNING *;

-- name: CancelPaymentOrder :execrows
UPDATE payment_orders
SET status = 'closed', closed_reason = 'cancelled', updated_at = ?
WHERE id = ? AND status = 'open' AND paid_micro_usd = 0;

-- name: ListExpiredOpenOrders :many
SELECT * FROM payment_orders
WHERE status = 'open' AND paid_micro_usd = 0 AND expires_at < ?
ORDER BY expires_at ASC
LIMIT ?;

-- name: CloseExpiredOpenOrder :execrows
UPDATE payment_orders
SET status = 'closed', closed_reason = 'expired', updated_at = ?
WHERE id = ? AND status = 'open' AND paid_micro_usd = 0;

-- name: ForceMarkOrderPaid :execrows
UPDATE payment_orders
SET status = 'paid',
    paid_at = COALESCE(paid_at, ?),
    updated_at = ?
WHERE id = ? AND status = 'open' AND paid_micro_usd > 0;

-- name: SettleClosedOrder :one
UPDATE payment_orders SET status='paid', paid_micro_usd=sqlc.arg(amount), paid_at=sqlc.narg(paid_at), updated_at=sqlc.arg(updated_at)
WHERE id=sqlc.arg(id) AND status='closed' AND paid_micro_usd=0 AND sqlc.arg(amount) >= amount_micro_usd-tolerance_micro_usd
RETURNING *;
