-- name: ListEVMChains :many
SELECT * FROM evm_chains ORDER BY CASE code WHEN 'bsc' THEN 1 WHEN 'arbitrum' THEN 2 WHEN 'base' THEN 3 WHEN 'polygon' THEN 4 ELSE 9 END;

-- name: GetEVMChain :one
SELECT * FROM evm_chains WHERE code = ?;

-- name: UpdateEVMChainEnabled :exec
UPDATE evm_chains SET enabled = ?, updated_at = ? WHERE code = ?;

-- name: InvalidateScanHealth :exec
UPDATE evm_chains SET last_scan_ok_at = NULL, gas_checked_at = NULL, gas_balance_wei = '';

-- name: UpdateEVMChainScanSuccess :execrows
UPDATE evm_chains
SET scan_start_block = CASE WHEN scan_start_block=0 THEN CAST(sqlc.arg(first_block) AS INTEGER) ELSE scan_start_block END,
    last_scanned_block = sqlc.arg(last_scanned_block), last_scanned_hash = sqlc.arg(last_scanned_hash),
    last_scan_ok_at = sqlc.narg(last_scan_ok_at), last_scan_error = '', updated_at = sqlc.arg(updated_at)
WHERE code = sqlc.arg(code)
  AND scan_start_block = sqlc.arg(expected_start_block)
  AND last_scanned_block = sqlc.arg(previous_block)
  AND last_scanned_hash = sqlc.arg(previous_hash)
  AND last_scan_error NOT LIKE 'CHAIN_REORG%' AND last_scan_error NOT LIKE 'RPC_DISAGREEMENT%';

-- name: UpdateEVMChainScanError :exec
UPDATE evm_chains
SET last_scan_error = ?, updated_at = ?
WHERE code = ? AND last_scan_error NOT LIKE 'CHAIN_REORG%' AND last_scan_error NOT LIKE 'RPC_DISAGREEMENT%';

-- name: UpdateEVMChainScanErrorCAS :execrows
UPDATE evm_chains
SET last_scan_error = sqlc.arg(last_scan_error), updated_at = sqlc.arg(updated_at)
WHERE code = sqlc.arg(code)
  AND scan_start_block = sqlc.arg(expected_start_block)
  AND last_scanned_block = sqlc.arg(previous_block)
  AND last_scanned_hash = sqlc.arg(previous_hash)
  AND last_scan_error NOT LIKE 'CHAIN_REORG%' AND last_scan_error NOT LIKE 'RPC_DISAGREEMENT%';

-- name: UpdateGasBalance :exec
UPDATE evm_chains SET gas_balance_wei = ?, gas_checked_at = ? WHERE code = ?;

-- name: ResetEVMChainCursor :exec
UPDATE evm_chains
SET scan_start_block = ?, last_scanned_block = 0, last_scanned_hash = '', last_scan_ok_at = NULL, last_scan_error = '', updated_at = ?
WHERE code = ?;

-- name: UpsertPendingTransfer :one
INSERT INTO pending_transfers (
    id, chain_code, tx_hash, log_index, receiver_id, owner_kind, owner_id,
    token_symbol, token_contract, from_address, to_address, block_number,
    confirmations, min_confirmations, raw_amount, amount_micro_usd, detected_at, updated_at
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(chain_code, tx_hash, log_index) DO UPDATE SET
    receiver_id = excluded.receiver_id, owner_kind = excluded.owner_kind, owner_id = excluded.owner_id,
    token_symbol = excluded.token_symbol, token_contract = excluded.token_contract,
    from_address = excluded.from_address, to_address = excluded.to_address,
    raw_amount = excluded.raw_amount, amount_micro_usd = excluded.amount_micro_usd,
    block_number = excluded.block_number, confirmations = excluded.confirmations,
    updated_at = excluded.updated_at
RETURNING *;

-- name: DeletePendingTransfer :exec
DELETE FROM pending_transfers WHERE chain_code = ? AND tx_hash = ? AND log_index = ?;

-- name: ListPendingTransfersByOwner :many
SELECT * FROM pending_transfers
WHERE owner_kind = ? AND owner_id = ?
ORDER BY detected_at DESC;

-- name: ListRecentPendingTransfers :many
SELECT p.* FROM pending_transfers p
WHERE CAST(sqlc.arg(app_id) AS TEXT) = '' OR EXISTS (
  SELECT 1 FROM receiver_addresses r
  WHERE r.id = p.receiver_id AND r.app_id = CAST(sqlc.arg(app_id) AS TEXT)
)
ORDER BY p.detected_at DESC
LIMIT sqlc.arg(limit_n);

-- name: CreateTransfer :exec
INSERT INTO transfers (
    id, app_id, receiver_id, owner_kind, owner_id, chain_code, token_symbol, token_contract,
    tx_hash, log_index, from_address, to_address, block_number, block_hash, confirmations,
    raw_amount, amount_micro_usd, kyt_status, kyt_summary, kyt_detail_json, status,
    manual_reason, reviewed_by, review_note,
    credited_at, swept_at, sweep_batch_id, swept_tx_hash, created_at, updated_at
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, '', '', ?, NULL, NULL, '', ?, ?);

-- name: GetTransferByID :one
SELECT * FROM transfers WHERE id = ?;

-- name: GetTransferByTxLog :one
SELECT * FROM transfers WHERE chain_code = ? AND tx_hash = ? AND log_index = ?;

-- name: ListTransfersByOwner :many
SELECT * FROM transfers
WHERE owner_kind = ? AND owner_id = ?
ORDER BY created_at DESC, id DESC
LIMIT ?;

-- name: ListTransfersByAppCursor :many
SELECT * FROM transfers
WHERE app_id = sqlc.arg(app_id)
  AND (CAST(sqlc.arg(cursor_at) AS TEXT) = '' OR created_at < CAST(sqlc.arg(cursor_at) AS TEXT) OR (created_at = CAST(sqlc.arg(cursor_at) AS TEXT) AND id < CAST(sqlc.arg(cursor_id) AS TEXT)))
ORDER BY created_at DESC, id DESC
LIMIT sqlc.arg(limit_n);

-- name: ListAdminTransfersCursor :many
SELECT sqlc.embed(transfers),
    CAST(EXISTS(SELECT 1 FROM payment_orders o WHERE o.id=transfers.owner_id AND transfers.owner_kind='payment_order' AND o.status='closed') AS INTEGER) AS closed_order,
    CAST(status = 'manual_review' AND kyt_status = 'clean'
    AND EXISTS (SELECT 1 FROM receiver_addresses r WHERE r.id = transfers.receiver_id AND r.quarantined_at IS NULL)
    AS INTEGER) AS can_approve FROM transfers
WHERE (CAST(sqlc.arg(status) AS TEXT) = '' OR status = CAST(sqlc.arg(status) AS TEXT))
  AND (CAST(sqlc.arg(chain_code) AS TEXT) = '' OR chain_code = CAST(sqlc.arg(chain_code) AS TEXT))
  AND (CAST(sqlc.arg(app_id) AS TEXT) = '' OR app_id = CAST(sqlc.arg(app_id) AS TEXT))
  AND (CAST(sqlc.arg(query) AS TEXT) = ''
       OR tx_hash LIKE '%' || CAST(sqlc.arg(query) AS TEXT) || '%'
       OR to_address LIKE '%' || CAST(sqlc.arg(query) AS TEXT) || '%'
       OR from_address LIKE '%' || CAST(sqlc.arg(query) AS TEXT) || '%'
       OR id LIKE '%' || CAST(sqlc.arg(query) AS TEXT) || '%'
       OR owner_id LIKE '%' || CAST(sqlc.arg(query) AS TEXT) || '%')
  AND (CAST(sqlc.arg(cursor_at) AS TEXT) = '' OR created_at < CAST(sqlc.arg(cursor_at) AS TEXT) OR (created_at = CAST(sqlc.arg(cursor_at) AS TEXT) AND id < CAST(sqlc.arg(cursor_id) AS TEXT)))
ORDER BY created_at DESC, id DESC
LIMIT sqlc.arg(limit_n);

-- name: ApproveManualTransfer :execrows
UPDATE transfers
SET status = 'credited',
    reviewed_by = ?,
    review_note = ?,
    credited_at = ?,
    updated_at = ?
WHERE transfers.id = ? AND status = 'manual_review' AND kyt_status = 'clean'
  AND EXISTS (SELECT 1 FROM receiver_addresses r WHERE r.id = transfers.receiver_id AND r.quarantined_at IS NULL);

-- name: RejectManualTransfer :execrows
UPDATE transfers
SET status = 'rejected',
    reviewed_by = ?,
    review_note = ?,
    updated_at = ?
WHERE id = ? AND status = 'manual_review';

-- name: ResolveRecheckedTransfer :execrows
UPDATE transfers
SET kyt_status = ?,
    kyt_summary = ?,
    kyt_detail_json = ?,
    status = ?,
    manual_reason = ?,
    reviewed_by = ?,
    review_note = ?,
    credited_at = COALESCE(?, credited_at),
    updated_at = ?
WHERE id = ? AND status = 'manual_review' AND kyt_status = 'error';

-- name: SumCreditedTransfersByOwner :one
SELECT CAST(COALESCE(SUM(amount_micro_usd), 0) AS INTEGER) AS total_micro_usd
FROM transfers
WHERE owner_kind = ? AND owner_id = ? AND status = 'credited';

-- name: ListTransfersForCSV :many
SELECT * FROM transfers
WHERE (CAST(sqlc.arg(from_at) AS TEXT) = '' OR created_at >= CAST(sqlc.arg(from_at) AS TEXT))
  AND (CAST(sqlc.arg(to_at) AS TEXT) = '' OR created_at <= CAST(sqlc.arg(to_at) AS TEXT))
  AND (CAST(sqlc.arg(app_id) AS TEXT) = '' OR app_id = CAST(sqlc.arg(app_id) AS TEXT))
  AND (CAST(sqlc.arg(chain_code) AS TEXT) = '' OR chain_code = CAST(sqlc.arg(chain_code) AS TEXT))
  AND (CAST(sqlc.arg(status) AS TEXT) = '' OR status = CAST(sqlc.arg(status) AS TEXT))
ORDER BY created_at DESC, id DESC
LIMIT sqlc.arg(limit_n);

-- name: PinScanStart :execrows
UPDATE evm_chains SET scan_start_block = ? WHERE code = ? AND scan_start_block = 0 AND last_scanned_block = 0 AND last_scan_error NOT LIKE 'CHAIN_REORG%' AND last_scan_error NOT LIKE 'RPC_DISAGREEMENT%';

-- name: ClearScannedPending :exec
DELETE FROM pending_transfers
WHERE chain_code = sqlc.arg(chain_code)
 AND block_number >= sqlc.arg(first_block) AND block_number <= sqlc.arg(last_block)
 AND receiver_id IN (sqlc.slice('receiver_ids'));

-- name: RecoverLateTransfer :execrows
UPDATE transfers SET status='treasury_only', reviewed_by=?, review_note=?, updated_at=?
WHERE transfers.id=? AND status='manual_review' AND kyt_status='clean' AND owner_kind='payment_order'
AND EXISTS (SELECT 1 FROM payment_orders o WHERE o.id=transfers.owner_id AND o.status='closed')
AND EXISTS (SELECT 1 FROM receiver_addresses r WHERE r.id=transfers.receiver_id AND r.quarantined_at IS NULL);

-- name: ListReviewQueue :many
SELECT sqlc.embed(transfers),
    CAST(EXISTS(SELECT 1 FROM payment_orders o WHERE o.id=transfers.owner_id AND transfers.owner_kind='payment_order' AND o.status='closed') AS INTEGER) AS closed_order,
    CAST(status = 'manual_review' AND kyt_status = 'clean'
    AND EXISTS (SELECT 1 FROM receiver_addresses r WHERE r.id = transfers.receiver_id AND r.quarantined_at IS NULL)
    AS INTEGER) AS can_approve FROM transfers
WHERE status = 'manual_review'
  AND (CAST(sqlc.arg(app_id) AS TEXT) = '' OR app_id = CAST(sqlc.arg(app_id) AS TEXT))
  AND (CAST(sqlc.arg(reason) AS TEXT) = '' OR manual_reason = CAST(sqlc.arg(reason) AS TEXT))
  AND amount_micro_usd >= CAST(sqlc.arg(min_amount) AS INTEGER)
  AND (CAST(sqlc.arg(max_amount) AS INTEGER) = 0 OR amount_micro_usd <= CAST(sqlc.arg(max_amount) AS INTEGER))
  AND (CAST(sqlc.arg(cursor_at) AS TEXT) = '' OR (created_at, id) > (CAST(sqlc.arg(cursor_at) AS TEXT), CAST(sqlc.arg(cursor_id) AS TEXT)))
ORDER BY created_at ASC, id ASC
LIMIT sqlc.arg(limit_n);

-- name: TransferNotifications :many
SELECT id, event_id, event_type, status, attempts, last_http_status, updated_at
FROM webhook_deliveries
WHERE app_id = sqlc.arg(app_id) AND event_id IN (
  'evt_dep_' || CAST(sqlc.arg(transfer_id) AS TEXT),
  'evt_min_' || CAST(sqlc.arg(transfer_id) AS TEXT),
  'evt_rev_' || CAST(sqlc.arg(transfer_id) AS TEXT),
  'evt_q_' || CAST(sqlc.arg(transfer_id) AS TEXT),
  'evt_ord_p_' || CAST(sqlc.arg(transfer_id) AS TEXT),
  'evt_ord_paid_' || CAST(sqlc.arg(order_id) AS TEXT),
  'evt_ord_exp_' || CAST(sqlc.arg(order_id) AS TEXT)
)
ORDER BY updated_at, id;

-- name: TransferReviews :many
SELECT id, action, actor, created_at, detail_json
FROM audit_logs
WHERE (entity_type = 'transfer' AND entity_id = CAST(sqlc.arg(transfer_id) AS TEXT))
   OR (entity_type = 'payment_order' AND entity_id = CAST(sqlc.arg(order_id) AS TEXT)
       AND action IN ('orders.fulfill', 'orders.recover', 'orders.force_mark_paid'))
ORDER BY created_at, id;

-- name: GetAdminTransfer :one
SELECT sqlc.embed(transfers),
    CAST(EXISTS(SELECT 1 FROM payment_orders o WHERE o.id=transfers.owner_id AND transfers.owner_kind='payment_order' AND o.status='closed') AS INTEGER) AS closed_order,
    CAST(status = 'manual_review' AND kyt_status = 'clean'
    AND EXISTS (SELECT 1 FROM receiver_addresses r WHERE r.id = transfers.receiver_id AND r.quarantined_at IS NULL)
    AS INTEGER) AS can_approve FROM transfers
WHERE transfers.id = ?;
