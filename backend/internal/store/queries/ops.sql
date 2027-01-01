-- name: AppendAuditLog :exec
INSERT INTO audit_logs (id, actor, action, entity_type, entity_id, detail_json, client_ip, created_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?);

-- name: ListAuditLogsCursor :many
SELECT * FROM audit_logs
WHERE (CAST(sqlc.arg(audit_id) AS TEXT) = '' OR id = CAST(sqlc.arg(audit_id) AS TEXT))
  AND (CAST(sqlc.arg(action_prefix) AS TEXT) = '' OR action LIKE CAST(sqlc.arg(action_prefix) AS TEXT) || '%')
  AND (CAST(sqlc.arg(cursor_at) AS TEXT) = '' OR created_at < CAST(sqlc.arg(cursor_at) AS TEXT) OR (created_at = CAST(sqlc.arg(cursor_at) AS TEXT) AND id < CAST(sqlc.arg(cursor_id) AS TEXT)))
ORDER BY created_at DESC, id DESC
LIMIT sqlc.arg(limit_n);

-- name: GetSystemSetting :one
SELECT value FROM system_settings WHERE key = ?;

-- name: UpsertSystemSetting :exec
INSERT INTO system_settings (key, value, updated_at)
VALUES (?, ?, ?)
ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at;

-- name: CreateAdminSession :exec
INSERT INTO admin_sessions (id, email, created_ip, expires_at, created_at)
VALUES (?, ?, ?, ?, ?);

-- name: GetAdminSession :one
SELECT * FROM admin_sessions WHERE id = ?;

-- name: DeleteAdminSession :exec
DELETE FROM admin_sessions WHERE id = ?;

-- name: DeleteExpiredAdminSessions :exec
DELETE FROM admin_sessions WHERE expires_at < ?;

-- name: GetOverviewMetrics :one
SELECT
    (SELECT COUNT(*) FROM transfers t1 WHERE t1.status = 'manual_review'
        AND (CAST(sqlc.arg(app_id) AS TEXT) = '' OR t1.app_id = CAST(sqlc.arg(app_id) AS TEXT))) AS pending_reviews,
    CAST(COALESCE((SELECT MIN(created_at) FROM transfers WHERE status = 'manual_review'
        AND (CAST(sqlc.arg(app_id) AS TEXT) = '' OR app_id = CAST(sqlc.arg(app_id) AS TEXT))), '') AS TEXT) AS oldest_review_at,
    (SELECT COUNT(*) FROM transfers t2 WHERE t2.status = 'credited' AND t2.created_at >= sqlc.arg(today_utc)
        AND (CAST(sqlc.arg(app_id) AS TEXT) = '' OR t2.app_id = CAST(sqlc.arg(app_id) AS TEXT))) AS today_credited_count,
    (SELECT CAST(COALESCE(SUM(t3.amount_micro_usd), 0) AS INTEGER) FROM transfers t3 WHERE t3.status = 'credited' AND t3.created_at >= sqlc.arg(today_utc)
        AND (CAST(sqlc.arg(app_id) AS TEXT) = '' OR t3.app_id = CAST(sqlc.arg(app_id) AS TEXT))) AS today_credited_micro_usd,
    (SELECT CAST(COALESCE(SUM(v.amount_micro_usd), 0) AS INTEGER) FROM v_sweepable_clean_transfers v
        WHERE (CAST(sqlc.arg(app_id) AS TEXT) = '' OR v.app_id = CAST(sqlc.arg(app_id) AS TEXT))) AS unswept_clean_micro_usd,
    (SELECT COUNT(*) FROM receiver_addresses r WHERE r.quarantined_at IS NOT NULL
        AND (CAST(sqlc.arg(app_id) AS TEXT) = '' OR r.app_id = CAST(sqlc.arg(app_id) AS TEXT))) AS quarantined_address_count,
    (SELECT COUNT(*) FROM webhook_deliveries w WHERE w.status = 'exhausted'
        AND (CAST(sqlc.arg(app_id) AS TEXT) = '' OR w.app_id = CAST(sqlc.arg(app_id) AS TEXT))) AS exhausted_webhooks_count,
    (SELECT COUNT(*) FROM sweep_batches s WHERE s.status = 'pending' AND s.created_at <= sqlc.arg(stale_sweep_before)
        AND (CAST(sqlc.arg(app_id) AS TEXT) = '' OR s.app_id = CAST(sqlc.arg(app_id) AS TEXT))) AS attention_sweeps_count,
    (SELECT COUNT(*) FROM applications a WHERE a.status = 'active'
        AND (CAST(sqlc.arg(app_id) AS TEXT) = '' OR a.id = CAST(sqlc.arg(app_id) AS TEXT))) AS active_apps_count;

-- name: CountOrderPaidMismatches :one
SELECT COUNT(*) FROM payment_orders o
WHERE o.paid_micro_usd != COALESCE((
    SELECT SUM(t.amount_micro_usd)
    FROM transfers t
    WHERE t.owner_kind = 'payment_order' AND t.owner_id = o.id AND t.status = 'credited'
), 0);

-- name: CountQuarantinedSweepViolations :one
SELECT COUNT(*) FROM transfers t
JOIN receiver_addresses r ON r.id = t.receiver_id
JOIN sweep_batches b ON b.id = t.sweep_batch_id
LEFT JOIN transfers risk ON risk.id = r.quarantine_transfer_id AND risk.receiver_id = r.id
WHERE t.kyt_status != 'clean' OR (r.quarantined_at IS NOT NULL AND (
  (b.status = 'pending' AND b.created_at > r.quarantined_at) OR
  (b.status = 'confirmed' AND CASE
   WHEN risk.id IS NOT NULL AND risk.chain_code = b.chain_code AND risk.block_number > 0 THEN
       b.block_number = 0 OR t.sweep_log_index IS NULL OR b.block_number > risk.block_number OR
       (b.block_number = risk.block_number AND (lower(b.block_hash) != lower(risk.block_hash) OR t.sweep_log_index >= risk.log_index))
   ELSE
       t.swept_at > r.quarantined_at AND NOT (
           b.block_number > 0 AND t.sweep_log_index IS NOT NULL AND EXISTS (
               SELECT 1 FROM audit_logs al
               WHERE al.entity_type = 'sweep_batch'
                 AND al.entity_id = b.id
                 AND al.action = 'sweeps.confirmed_quarantined_history'
           )
       )
   END)
));

-- name: CountUncleanAutoCreditViolations :one
SELECT COUNT(*) FROM transfers
WHERE status = 'credited' AND kyt_status != 'clean';

-- name: LedgerCounts :one
SELECT (SELECT COUNT(*) FROM applications) AS applications,
       (SELECT COUNT(*) FROM receiver_addresses) AS receivers,
       (SELECT COUNT(*) FROM transfers) AS transfers,
       (SELECT COUNT(*) FROM sweep_batches WHERE status='pending') AS pending_sweeps;

-- name: ConsumeTOTP :execrows
INSERT INTO system_settings (key, value, updated_at) VALUES ('admin_totp_step', ?, ?)
ON CONFLICT(key) DO UPDATE SET value=excluded.value, updated_at=excluded.updated_at
WHERE CAST(system_settings.value AS INTEGER)<CAST(excluded.value AS INTEGER);

-- name: CountInvalidRecoveries :one
SELECT COUNT(*) FROM transfers t
LEFT JOIN payment_orders o ON o.id=t.owner_id
LEFT JOIN sweep_batches b ON b.id=t.sweep_batch_id
WHERE t.status='treasury_only' AND (
    t.owner_kind!='payment_order' OR o.closed_reason IS NULL OR o.closed_reason='' OR
    t.kyt_status!='clean' OR t.credited_at IS NOT NULL OR t.review_note='' OR
    (t.sweep_batch_id IS NOT NULL AND (b.mode!='offline' OR b.status!='confirmed' OR t.swept_at IS NULL))
);
