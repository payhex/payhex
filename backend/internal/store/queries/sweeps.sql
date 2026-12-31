-- name: ListSweepableCleanTransfers :many
WITH eligible AS (
    SELECT * FROM v_sweepable_clean_transfers
    WHERE chain_code = sqlc.arg(chain_code)
      AND receiver_id > CAST(sqlc.arg(after_receiver) AS TEXT)
      AND (CAST(sqlc.arg(app_id) AS TEXT) = '' OR app_id = sqlc.arg(app_id))
      AND (CAST(sqlc.arg(token_symbol) AS TEXT) = '' OR token_symbol = sqlc.arg(token_symbol))
), first_group AS (
    SELECT app_id, token_contract FROM eligible ORDER BY created_at, transfer_id LIMIT 1
), selected AS (
    SELECT e.receiver_id FROM eligible e
    JOIN first_group g ON g.app_id = e.app_id AND g.token_contract = e.token_contract
    GROUP BY e.receiver_id ORDER BY e.receiver_id LIMIT 33
)
SELECT v.* FROM v_sweepable_clean_transfers v
JOIN first_group g ON g.app_id = v.app_id AND g.token_contract = v.token_contract
JOIN selected s ON s.receiver_id = v.receiver_id
WHERE v.chain_code = sqlc.arg(chain_code)
ORDER BY v.receiver_id, v.created_at, v.transfer_id;

-- name: ListAutoSweepableCleanTransfers :many
WITH grouped AS (
    SELECT
        c.receiver_id AS receiver_id,
        CAST(SUM(c.amount_micro_usd) AS INTEGER) AS receiver_micro_usd
    FROM v_sweepable_clean_transfers c
    WHERE c.chain_code = sqlc.arg(chain_code)
      AND c.app_id = sqlc.arg(app_id)
      AND c.token_symbol = sqlc.arg(token_symbol)
      AND c.manual_only = 0
    GROUP BY c.receiver_id
    HAVING SUM(c.amount_micro_usd) > 0
), selected AS (
    SELECT g.receiver_id, g.receiver_micro_usd
    FROM grouped g
    WHERE CAST(sqlc.arg(after_receiver) AS TEXT) = ''
       OR g.receiver_micro_usd < CAST(sqlc.arg(after_micro_usd) AS INTEGER)
       OR (g.receiver_micro_usd = CAST(sqlc.arg(after_micro_usd) AS INTEGER) AND g.receiver_id > CAST(sqlc.arg(after_receiver) AS TEXT))
    ORDER BY g.receiver_micro_usd DESC, g.receiver_id ASC
    LIMIT 33
)
SELECT v.* FROM v_sweepable_clean_transfers v
JOIN selected s ON s.receiver_id = v.receiver_id
WHERE v.chain_code = sqlc.arg(chain_code)
  AND v.app_id = sqlc.arg(app_id)
  AND v.token_symbol = sqlc.arg(token_symbol)
  AND v.manual_only = 0
ORDER BY s.receiver_micro_usd DESC, v.receiver_id ASC, v.created_at ASC, v.transfer_id ASC;

-- name: ListAutoSweepableTransfersByReceivers :many
WITH grouped AS (
    SELECT
        c.receiver_id AS receiver_id,
        CAST(SUM(c.amount_micro_usd) AS INTEGER) AS receiver_micro_usd
    FROM v_sweepable_clean_transfers c
    WHERE c.chain_code = sqlc.arg(chain_code)
      AND c.app_id = sqlc.arg(app_id)
      AND c.token_symbol = sqlc.arg(token_symbol)
      AND c.manual_only = 0
      AND c.receiver_id IN (sqlc.slice('receiver_ids'))
    GROUP BY c.receiver_id
    HAVING SUM(c.amount_micro_usd) > 0
)
SELECT v.* FROM v_sweepable_clean_transfers v
JOIN grouped g ON g.receiver_id = v.receiver_id
WHERE v.chain_code = sqlc.arg(chain_code)
  AND v.app_id = sqlc.arg(app_id)
  AND v.token_symbol = sqlc.arg(token_symbol)
  AND v.manual_only = 0
ORDER BY g.receiver_micro_usd DESC, v.receiver_id ASC, v.created_at ASC, v.transfer_id ASC;

-- name: ListTransfersBeforeSweep :many
SELECT * FROM transfers
WHERE chain_code = sqlc.arg(chain_code) AND token_contract = sqlc.arg(token_contract)
  AND receiver_id = sqlc.arg(receiver_id) AND sweep_batch_id IS NULL
  AND (block_number < sqlc.arg(block_number)
       OR (block_number = sqlc.arg(block_number) AND log_index < sqlc.arg(log_index)));

-- name: ListBatchTransfers :many
SELECT * FROM transfers WHERE sweep_batch_id = ?;

-- name: ListUnsweptTransfersByReceiver :many
SELECT * FROM transfers
WHERE receiver_id = ? AND chain_code = ? AND token_contract = ? AND swept_at IS NULL
ORDER BY block_number ASC, log_index ASC, id ASC;

-- name: MaxExecutorBatchNonce :one
SELECT CAST(COALESCE(MAX(nonce), -1) AS INTEGER) AS max_nonce
FROM sweep_batches
WHERE chain_code = sqlc.arg(chain_code)
  AND lower(sender_address) = lower(CAST(sqlc.arg(sender_address) AS TEXT))
  AND nonce IS NOT NULL
  AND status IN ('confirmed', 'voided');

-- name: SummarizeSweepableGroups :many
SELECT
    app_id,
    app_hash_hex,
    chain_code,
    token_symbol,
    token_contract,
    CAST(MAX(manual_only) AS INTEGER) AS includes_recovery,
    COUNT(*) AS transfer_count,
    COUNT(DISTINCT receiver_id) AS receiver_count,
    CAST(COALESCE(SUM(amount_micro_usd), 0) AS INTEGER) AS total_micro_usd,
    CAST(MIN(created_at) AS TEXT) AS oldest_created_at
FROM v_sweepable_clean_transfers
WHERE CAST(sqlc.arg(automatic) AS INTEGER)=0 OR manual_only=0
GROUP BY app_id, app_hash_hex, chain_code, token_symbol, token_contract
ORDER BY total_micro_usd DESC;

-- name: SumQuarantinedUnsweptMicroUSD :one
SELECT CAST(COALESCE(SUM(t.amount_micro_usd), 0) AS INTEGER) AS total_micro_usd
FROM transfers t
JOIN receiver_addresses r ON r.id = t.receiver_id
WHERE t.sweep_batch_id IS NULL
  AND t.status IN ('credited', 'below_minimum', 'manual_review','treasury_only')
  AND r.quarantined_at IS NOT NULL
  AND (CAST(sqlc.arg(app_id) AS TEXT) = '' OR t.app_id = CAST(sqlc.arg(app_id) AS TEXT));

-- name: CreateSweepBatch :exec
INSERT INTO sweep_batches (
    id, app_id, chain_code, token_symbol, token_contract, vault_address,
    mode, tx_hash, nonce, sender_address, total_micro_usd, item_count, status, error_summary,
    created_at, updated_at
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: GetSweepBatchByID :one
SELECT * FROM sweep_batches WHERE id = ?;

-- name: GetSweepBatchByChainTxHash :one
SELECT * FROM sweep_batches
WHERE chain_code = ? AND tx_hash = ?;

-- name: ListSweepBatches :many
SELECT * FROM sweep_batches
WHERE (CAST(sqlc.arg(stale_before) AS TEXT) = '' OR (status = 'pending' AND created_at <= CAST(sqlc.arg(stale_before) AS TEXT)))
  AND (CAST(sqlc.arg(app_id) AS TEXT) = '' OR app_id = CAST(sqlc.arg(app_id) AS TEXT))
  AND (CAST(sqlc.arg(chain_code) AS TEXT) = '' OR chain_code = CAST(sqlc.arg(chain_code) AS TEXT))
  AND (CAST(sqlc.arg(status) AS TEXT) = '' OR status = CAST(sqlc.arg(status) AS TEXT))
ORDER BY created_at DESC
LIMIT sqlc.arg(limit_n);

-- name: ListPendingSweepBatches :many
SELECT * FROM sweep_batches WHERE status = 'pending' ORDER BY created_at ASC;

-- name: CountPendingSweepBatchesByChain :one
SELECT COUNT(*) FROM sweep_batches
WHERE chain_code = ? AND status = 'pending';

-- name: TransitionSweepBatchStatus :execrows
UPDATE sweep_batches
SET status = sqlc.arg(next_status),
    original_tx_hash = CASE WHEN CAST(sqlc.arg(next_tx_hash) AS TEXT) <> '' AND CAST(sqlc.arg(next_tx_hash) AS TEXT) <> tx_hash THEN tx_hash ELSE original_tx_hash END,
    void_reason = sqlc.arg(void_reason),
    tx_hash = CASE WHEN CAST(sqlc.arg(next_tx_hash) AS TEXT) != '' THEN CAST(sqlc.arg(next_tx_hash) AS TEXT) ELSE tx_hash END,
    error_summary = sqlc.arg(error_summary),
    updated_at = sqlc.arg(updated_at)
WHERE id = sqlc.arg(id) AND status = sqlc.arg(expected_status);

-- name: ReserveTransferForSweep :execrows
UPDATE transfers SET sweep_batch_id = ?, updated_at = ?
WHERE id = ? AND id IN (SELECT transfer_id FROM v_sweepable_clean_transfers WHERE transfer_id = transfers.id AND manual_only=0);

-- name: RecordSweepEvidence :execrows
UPDATE sweep_batches SET block_number=?, block_hash=? WHERE id=? AND status!='pending' AND block_number=0;

-- name: RecordSweepTransfer :execrows
UPDATE transfers SET sweep_batch_id = sqlc.narg(batch_id), swept_at = sqlc.narg(swept_at), swept_tx_hash = sqlc.arg(tx_hash),
    sweep_log_index=sqlc.narg(log_index), updated_at = sqlc.arg(updated_at)
WHERE id = sqlc.arg(id) AND swept_at IS NULL AND sweep_batch_id IS sqlc.narg(previous_batch_id)
    AND kyt_status = 'clean' AND status IN ('credited','below_minimum','treasury_only');

-- name: ReleaseVoidedSweepTransfers :exec
UPDATE transfers
SET swept_at = NULL, sweep_batch_id = NULL, swept_tx_hash = '', sweep_log_index = NULL, updated_at = ?
WHERE sweep_batch_id = ?;
