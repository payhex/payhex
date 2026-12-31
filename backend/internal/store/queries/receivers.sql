-- name: CreateReceiverAddress :exec
INSERT INTO receiver_addresses (
    id, app_id, owner_kind, owner_id, salt_hex, address,
    quarantined_at, quarantine_reason, created_at, updated_at
) VALUES (?, ?, ?, ?, ?, ?, NULL, '', ?, ?);

-- name: GetReceiverAddressByID :one
SELECT * FROM receiver_addresses WHERE id = ?;

-- name: GetReceiverAddressByHex :one
SELECT * FROM receiver_addresses WHERE address = ?;

-- name: GetActiveReceiverByOwner :one
SELECT * FROM receiver_addresses
WHERE owner_kind = ? AND owner_id = ? AND quarantined_at IS NULL AND retired_at IS NULL
LIMIT 1;

-- name: ListReceiversByOwner :many
SELECT * FROM receiver_addresses
WHERE owner_kind = ? AND owner_id = ?
ORDER BY created_at DESC;

-- name: ListActiveScanReceiverAddresses :many
SELECT r.*
FROM receiver_addresses r
LEFT JOIN payment_orders o ON r.owner_kind = 'payment_order' AND o.id = r.owner_id
WHERE r.owner_kind = 'deposit_account'
   OR o.status = 'open'
   OR o.updated_at >= ?
   OR EXISTS (SELECT 1 FROM pending_transfers p WHERE p.receiver_id = r.id)
   OR EXISTS (SELECT 1 FROM transfers t WHERE t.receiver_id = r.id AND t.sweep_batch_id IS NULL)
ORDER BY r.created_at ASC;

-- name: ListQuarantinedReceivers :many
SELECT r.*, a.name AS app_name,
 CAST(r.owner_kind='deposit_account' AND NOT EXISTS (SELECT 1 FROM receiver_addresses x
 WHERE x.owner_id=r.owner_id AND x.owner_kind=r.owner_kind AND x.quarantined_at IS NULL AND x.retired_at IS NULL) AS INTEGER) AS can_replace
FROM receiver_addresses r
JOIN applications a ON a.id = r.app_id
WHERE r.quarantined_at IS NOT NULL
  AND (CAST(sqlc.arg(app_id) AS TEXT) = '' OR r.app_id = CAST(sqlc.arg(app_id) AS TEXT))
  AND (CAST(sqlc.arg(cursor_time) AS TEXT) = '' OR (r.quarantined_at, r.id) < (sqlc.arg(cursor_time), sqlc.arg(cursor_id)))
ORDER BY r.quarantined_at DESC, r.id DESC
LIMIT sqlc.arg(limit_n);

-- name: CountQuarantinedReceivers :one
SELECT COUNT(*) FROM receiver_addresses WHERE quarantined_at IS NOT NULL
  AND (CAST(sqlc.arg(app_id) AS TEXT) = '' OR app_id = CAST(sqlc.arg(app_id) AS TEXT));

-- name: QuarantineReceiverAddress :exec
UPDATE receiver_addresses
SET quarantined_at = ?, quarantine_transfer_id = ?, quarantine_reason = ?, updated_at = ?
WHERE id = ? AND quarantined_at IS NULL;

-- name: RetireReceiverAddress :execrows
UPDATE receiver_addresses SET retired_at = ?, updated_at = ?
WHERE id = ? AND retired_at IS NULL AND quarantined_at IS NULL;

-- name: ListReceiverDerivations :many
SELECT r.id, r.app_id, a.app_hash_hex, r.salt_hex, r.address
FROM receiver_addresses r
JOIN applications a ON a.id = r.app_id
WHERE r.id > sqlc.arg(after_id)
ORDER BY r.id
LIMIT 512;
