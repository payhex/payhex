-- name: CreateApplication :exec
INSERT INTO applications (
    id, app_hash_hex, name, brand_name, brand_logo_url, hosted_checkout_enabled,
    api_key_hash, api_key_prefix, webhook_url, webhook_secret_enc,
    prev_webhook_secret_enc, prev_webhook_secret_expires_at, ip_allowlist_json,
    min_deposit_micro_usd, order_tolerance_micro_usd, auto_rotate_on_quarantine,
    status, created_at, updated_at, brand_accent
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, '', NULL, ?, ?, ?, ?, ?, ?, ?, COALESCE(NULLIF(CAST(sqlc.arg(brand_accent) AS TEXT), ''), 'graphite'));

-- name: GetApplicationByID :one
SELECT * FROM applications WHERE id = ?;

-- name: GetApplicationByAPIKeyHash :one
SELECT * FROM applications WHERE api_key_hash = ?;

-- name: ListApplications :many
SELECT * FROM applications ORDER BY created_at DESC;

-- name: UpdateApplication :exec
UPDATE applications
SET name = ?, brand_name = ?, brand_accent = ?, brand_logo_url = ?, hosted_checkout_enabled = ?,
    webhook_url = ?, ip_allowlist_json = ?, min_deposit_micro_usd = ?,
    order_tolerance_micro_usd = ?, auto_rotate_on_quarantine = ?, status = ?, updated_at = ?
WHERE id = ?;

-- name: RotateApplicationAPIKey :exec
UPDATE applications
SET api_key_hash = ?, api_key_prefix = ?, updated_at = ?
WHERE id = ?;

-- name: RotateApplicationWebhookSecret :exec
UPDATE applications
SET prev_webhook_secret_enc = webhook_secret_enc,
    prev_webhook_secret_expires_at = ?,
    webhook_secret_enc = ?,
    updated_at = ?
WHERE id = ?;

-- name: RekeyApplicationWebhookSecrets :exec
UPDATE applications
SET webhook_secret_enc = ?,
    prev_webhook_secret_enc = ?,
    updated_at = ?
WHERE id = ?;

-- name: ListApplicationWebhookSecrets :many
SELECT id, webhook_secret_enc, prev_webhook_secret_enc
FROM applications
WHERE webhook_url != '' OR webhook_secret_enc != '' OR prev_webhook_secret_enc != '';
