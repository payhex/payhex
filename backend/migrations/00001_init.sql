-- +goose Up
-- PayHex v1.0 final baseline schema (13 focused tables + 1 authoritative clean-sweep view)
-- Strictly zero infrastructure secrets (RPC URLs, GoPlus keys, Safe owner, contracts stay in immutable .env)

CREATE TABLE applications (
    id                             TEXT PRIMARY KEY,
    app_hash_hex                   TEXT NOT NULL UNIQUE,
    name                           TEXT NOT NULL,
    brand_name                     TEXT NOT NULL DEFAULT '',
    brand_logo_url                 TEXT NOT NULL DEFAULT '',
    hosted_checkout_enabled        INTEGER NOT NULL DEFAULT 1 CHECK (hosted_checkout_enabled IN (0, 1)),
    api_key_hash                   TEXT NOT NULL UNIQUE,
    api_key_prefix                 TEXT NOT NULL,
    webhook_url                    TEXT NOT NULL DEFAULT '',
    webhook_secret_enc             TEXT NOT NULL DEFAULT '',
    prev_webhook_secret_enc        TEXT NOT NULL DEFAULT '',
    prev_webhook_secret_expires_at TEXT,
    ip_allowlist_json              TEXT NOT NULL DEFAULT '[]',
    min_deposit_micro_usd          INTEGER NOT NULL DEFAULT 1000000 CHECK (min_deposit_micro_usd >= 0),
    order_tolerance_micro_usd      INTEGER NOT NULL DEFAULT 10000 CHECK (order_tolerance_micro_usd >= 0),
    auto_rotate_on_quarantine      INTEGER NOT NULL DEFAULT 1 CHECK (auto_rotate_on_quarantine IN (0, 1)),
    status                         TEXT NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'disabled')),
    created_at                     TEXT NOT NULL,
    updated_at                     TEXT NOT NULL
);

CREATE TABLE evm_chains (
    code               TEXT PRIMARY KEY,
    enabled            INTEGER NOT NULL DEFAULT 0 CHECK (enabled IN (0, 1)),
    scan_start_block   INTEGER NOT NULL DEFAULT 0,
    last_scanned_block INTEGER NOT NULL DEFAULT 0 CHECK (last_scanned_block >= 0),
    last_scanned_hash  TEXT NOT NULL DEFAULT '',
    gas_balance_wei    TEXT NOT NULL DEFAULT '',
    gas_checked_at     TEXT,
    last_scan_ok_at    TEXT,
    last_scan_error    TEXT NOT NULL DEFAULT '',
    updated_at         TEXT NOT NULL
);

INSERT INTO evm_chains (code, enabled, last_scanned_block, last_scanned_hash, last_scan_error, updated_at) VALUES
    ('bsc',      1, 0, '', '', '2026-01-01T00:00:00Z'),
    ('arbitrum', 1, 0, '', '', '2026-01-01T00:00:00Z'),
    ('base',     1, 0, '', '', '2026-01-01T00:00:00Z'),
    ('polygon',  1, 0, '', '', '2026-01-01T00:00:00Z');

CREATE TABLE deposit_accounts (
    id               TEXT PRIMARY KEY,
    app_id           TEXT NOT NULL REFERENCES applications(id),
    external_user_id TEXT NOT NULL,
    metadata_json    TEXT NOT NULL DEFAULT '{}',
    created_at       TEXT NOT NULL,
    updated_at       TEXT NOT NULL,
    UNIQUE(app_id, external_user_id)
);

CREATE INDEX idx_deposit_accounts_created ON deposit_accounts(created_at DESC, id DESC);

CREATE TABLE payment_links (
    id               TEXT PRIMARY KEY,
    app_id           TEXT NOT NULL REFERENCES applications(id),
    slug             TEXT NOT NULL UNIQUE,
    title            TEXT NOT NULL,
    description      TEXT NOT NULL DEFAULT '',
    amount_micro_usd INTEGER CHECK (amount_micro_usd IS NULL OR amount_micro_usd > 0),
    collect_email    INTEGER NOT NULL DEFAULT 0 CHECK (collect_email IN (0, 1)),
    collect_note     INTEGER NOT NULL DEFAULT 0 CHECK (collect_note IN (0, 1)),
    redirect_url     TEXT NOT NULL DEFAULT '',
    expires_minutes  INTEGER NOT NULL DEFAULT 60 CHECK (expires_minutes BETWEEN 5 AND 1440),
    active           INTEGER NOT NULL DEFAULT 1 CHECK (active IN (0, 1)),
    created_at       TEXT NOT NULL,
    updated_at       TEXT NOT NULL
);

CREATE TABLE payment_orders (
    id                  TEXT PRIMARY KEY,
    app_id              TEXT NOT NULL REFERENCES applications(id),
    external_order_id   TEXT NOT NULL,
    public_token        TEXT NOT NULL UNIQUE,
    payment_link_id     TEXT REFERENCES payment_links(id),
    payer_email         TEXT NOT NULL DEFAULT '',
    payer_note          TEXT NOT NULL DEFAULT '',
    metadata_json       TEXT NOT NULL DEFAULT '{}',
    amount_micro_usd    INTEGER NOT NULL CHECK (amount_micro_usd > 0),
    paid_micro_usd      INTEGER NOT NULL DEFAULT 0 CHECK (paid_micro_usd >= 0),
    tolerance_micro_usd INTEGER NOT NULL DEFAULT 0 CHECK (tolerance_micro_usd >= 0),
    redirect_url        TEXT NOT NULL DEFAULT '',
    expires_at          TEXT NOT NULL,
    status              TEXT NOT NULL DEFAULT 'open' CHECK (status IN ('open', 'paid', 'closed')),
    closed_reason       TEXT NOT NULL DEFAULT '' CHECK (closed_reason IN ('','expired','cancelled')),
    paid_at             TEXT,
    created_at          TEXT NOT NULL,
    updated_at          TEXT NOT NULL,
    UNIQUE(app_id, external_order_id)
);

CREATE INDEX idx_payment_orders_app_created ON payment_orders(app_id, created_at DESC, id DESC);
CREATE INDEX idx_payment_orders_open_expires ON payment_orders(expires_at ASC) WHERE status = 'open' AND paid_micro_usd = 0;

CREATE TABLE receiver_addresses (
    id                TEXT PRIMARY KEY,
    app_id            TEXT NOT NULL REFERENCES applications(id),
    owner_kind        TEXT NOT NULL CHECK (owner_kind IN ('deposit_account', 'payment_order')),
    owner_id          TEXT NOT NULL,
    salt_hex          TEXT NOT NULL UNIQUE,
    address           TEXT NOT NULL UNIQUE,
    retired_at        TEXT,
    quarantine_transfer_id TEXT NOT NULL DEFAULT '',
    quarantined_at    TEXT,
    quarantine_reason TEXT NOT NULL DEFAULT '',
    created_at        TEXT NOT NULL,
    updated_at        TEXT NOT NULL
);

-- At most one active (non-quarantined) receiver address per deposit account or payment order.
CREATE UNIQUE INDEX idx_receiver_active_owner
    ON receiver_addresses(owner_kind, owner_id)
    WHERE quarantined_at IS NULL AND retired_at IS NULL;

-- +goose StatementBegin
CREATE TRIGGER prevent_quarantine_removal
BEFORE UPDATE OF quarantined_at ON receiver_addresses
WHEN OLD.quarantined_at IS NOT NULL AND NEW.quarantined_at IS NOT OLD.quarantined_at
BEGIN
    SELECT RAISE(ABORT, 'receiver quarantine is permanent');
END;
-- +goose StatementEnd

CREATE INDEX idx_receiver_quarantined
    ON receiver_addresses(quarantined_at)
    WHERE quarantined_at IS NOT NULL;

CREATE TABLE pending_transfers (
    id                TEXT PRIMARY KEY,
    chain_code        TEXT NOT NULL REFERENCES evm_chains(code),
    tx_hash           TEXT NOT NULL,
    log_index         INTEGER NOT NULL,
    receiver_id       TEXT NOT NULL REFERENCES receiver_addresses(id),
    owner_kind        TEXT NOT NULL CHECK (owner_kind IN ('deposit_account', 'payment_order')),
    owner_id          TEXT NOT NULL,
    token_symbol      TEXT NOT NULL,
    token_contract    TEXT NOT NULL,
    from_address      TEXT NOT NULL,
    to_address        TEXT NOT NULL,
    block_number      INTEGER NOT NULL,
    confirmations     INTEGER NOT NULL DEFAULT 0,
    min_confirmations INTEGER NOT NULL,
    raw_amount        TEXT NOT NULL,
    amount_micro_usd  INTEGER NOT NULL CHECK (amount_micro_usd >= 0),
    detected_at       TEXT NOT NULL,
    updated_at        TEXT NOT NULL,
    UNIQUE(chain_code, tx_hash, log_index)
);

CREATE INDEX idx_pending_owner ON pending_transfers(owner_kind, owner_id);

CREATE TABLE sweep_batches (
    id              TEXT PRIMARY KEY,
    app_id          TEXT NOT NULL REFERENCES applications(id),
    chain_code      TEXT NOT NULL REFERENCES evm_chains(code),
    token_symbol    TEXT NOT NULL,
    token_contract  TEXT NOT NULL,
    vault_address   TEXT NOT NULL,
    mode            TEXT NOT NULL CHECK (mode IN ('auto', 'offline')),
    tx_hash         TEXT NOT NULL DEFAULT '',
    original_tx_hash TEXT NOT NULL DEFAULT '',
    block_number    INTEGER NOT NULL DEFAULT 0,
    block_hash      TEXT NOT NULL DEFAULT '',
    void_reason     TEXT NOT NULL DEFAULT '' CHECK (void_reason IN ('', 'reverted', 'superseded')),
    nonce           INTEGER,
    sender_address  TEXT NOT NULL DEFAULT '',
    total_micro_usd INTEGER NOT NULL CHECK (total_micro_usd >= 0),
    item_count      INTEGER NOT NULL CHECK (item_count > 0),
    status          TEXT NOT NULL CHECK (status IN ('pending', 'confirmed', 'voided')),
    error_summary   TEXT NOT NULL DEFAULT '',
    created_at      TEXT NOT NULL,
    updated_at      TEXT NOT NULL,
    CHECK ((status='voided') = (void_reason!=''))
);

CREATE INDEX idx_sweep_batches_status ON sweep_batches(status, created_at DESC);
CREATE UNIQUE INDEX idx_pending_auto_sweep ON sweep_batches(chain_code)
    WHERE mode = 'auto' AND status = 'pending';
CREATE UNIQUE INDEX idx_sweep_batches_chain_tx
    ON sweep_batches(chain_code, tx_hash)
    WHERE tx_hash != '';

CREATE TABLE transfers (
    id               TEXT PRIMARY KEY,
    app_id           TEXT NOT NULL REFERENCES applications(id),
    receiver_id      TEXT NOT NULL REFERENCES receiver_addresses(id),
    owner_kind       TEXT NOT NULL CHECK (owner_kind IN ('deposit_account', 'payment_order')),
    owner_id         TEXT NOT NULL,
    chain_code       TEXT NOT NULL REFERENCES evm_chains(code),
    token_symbol     TEXT NOT NULL,
    token_contract   TEXT NOT NULL,
    tx_hash          TEXT NOT NULL,
    log_index        INTEGER NOT NULL,
    from_address     TEXT NOT NULL,
    to_address       TEXT NOT NULL,
    block_number     INTEGER NOT NULL,
    block_hash       TEXT NOT NULL,
    confirmations    INTEGER NOT NULL,
    raw_amount       TEXT NOT NULL,
    amount_micro_usd INTEGER NOT NULL CHECK (amount_micro_usd >= 0),
    kyt_status       TEXT NOT NULL CHECK (kyt_status IN ('clean', 'flagged', 'error')),
    kyt_summary      TEXT NOT NULL DEFAULT '',
    kyt_detail_json  TEXT NOT NULL DEFAULT '{}',
    status           TEXT NOT NULL CHECK (status IN ('credited', 'below_minimum', 'manual_review', 'rejected', 'treasury_only')),
    manual_reason    TEXT NOT NULL DEFAULT '',
    reviewed_by      TEXT NOT NULL DEFAULT '',
    review_note      TEXT NOT NULL DEFAULT '',
    credited_at      TEXT,
    sweep_log_index  INTEGER,
    swept_at         TEXT,
    sweep_batch_id   TEXT REFERENCES sweep_batches(id),
    swept_tx_hash    TEXT NOT NULL DEFAULT '',
    created_at       TEXT NOT NULL,
    updated_at       TEXT NOT NULL,
    CHECK (status NOT IN ('credited', 'below_minimum','treasury_only') OR kyt_status = 'clean'),
    CHECK (status != 'treasury_only' OR (owner_kind='payment_order' AND credited_at IS NULL)),
    CHECK ((swept_at IS NULL AND swept_tx_hash = '') OR
           (swept_at IS NOT NULL AND swept_tx_hash != '' AND sweep_batch_id IS NOT NULL)),
    UNIQUE(chain_code, tx_hash, log_index)
);

CREATE INDEX idx_transfers_app_created ON transfers(app_id, created_at DESC, id DESC);
CREATE INDEX idx_transfers_status ON transfers(status, created_at DESC);
CREATE INDEX idx_transfers_owner ON transfers(owner_kind, owner_id, created_at DESC);
CREATE INDEX idx_transfers_by_receiver ON transfers(receiver_id, chain_code, token_contract, block_number, log_index) WHERE sweep_batch_id IS NULL;
CREATE INDEX idx_transfers_unswept ON transfers(chain_code, token_contract, app_id) WHERE sweep_batch_id IS NULL;
CREATE INDEX idx_transfers_sweep_batch ON transfers(sweep_batch_id) WHERE sweep_batch_id IS NOT NULL;

CREATE TABLE webhook_deliveries (
    id               TEXT PRIMARY KEY,
    app_id           TEXT NOT NULL REFERENCES applications(id),
    event_id         TEXT NOT NULL UNIQUE,
    event_type       TEXT NOT NULL,
    payload_json     TEXT NOT NULL,
    attempts         INTEGER NOT NULL DEFAULT 0,
    next_attempt_at  TEXT NOT NULL,
    last_http_status INTEGER NOT NULL DEFAULT 0,
    last_error       TEXT NOT NULL DEFAULT '',
    status           TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'delivered', 'exhausted')),
    created_at       TEXT NOT NULL,
    updated_at       TEXT NOT NULL
);

CREATE INDEX idx_webhook_deliveries_due ON webhook_deliveries(status, next_attempt_at ASC);
CREATE INDEX idx_webhook_deliveries_app ON webhook_deliveries(app_id, created_at DESC, id DESC);

CREATE TABLE admin_sessions (
    id         TEXT PRIMARY KEY,
    email      TEXT NOT NULL,
    created_ip TEXT NOT NULL DEFAULT '',
    expires_at TEXT NOT NULL,
    created_at TEXT NOT NULL
);

CREATE TABLE audit_logs (
    id          TEXT PRIMARY KEY,
    actor       TEXT NOT NULL,
    action      TEXT NOT NULL,
    entity_type TEXT NOT NULL,
    entity_id   TEXT NOT NULL,
    detail_json TEXT NOT NULL DEFAULT '{}',
    client_ip   TEXT NOT NULL DEFAULT '',
    created_at  TEXT NOT NULL
);

CREATE INDEX idx_audit_logs_created ON audit_logs(created_at DESC, id DESC);

-- Immutable audit log guard triggers
-- +goose StatementBegin
CREATE TRIGGER trg_audit_logs_no_update
BEFORE UPDATE ON audit_logs
BEGIN
    SELECT RAISE(ABORT, 'audit_logs is append-only');
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_audit_logs_no_delete
BEFORE DELETE ON audit_logs
BEGIN
    SELECT RAISE(ABORT, 'audit_logs is append-only');
END;
-- +goose StatementEnd

CREATE TABLE system_settings (
    key        TEXT PRIMARY KEY,
    value      TEXT NOT NULL,
    updated_at TEXT NOT NULL
);

INSERT INTO system_settings (key, value, updated_at) VALUES
    ('maintenance_freeze',        'false',    '2026-01-01T00:00:00Z'),
    ('sweep_threshold_micro_usd', '50000000', '2026-01-01T00:00:00Z'),
    ('auto_sweep_enabled',        'true',     '2026-01-01T00:00:00Z');

-- Authoritative clean-sweep view: strictly excludes quarantined addresses, non-clean KYT,
-- and any (receiver, chain, token) that currently holds unswept manual_review/rejected/non-clean
-- or unconfirmed pending transfers (since on-chain batchSweep sweeps the full ERC-20 balance).
CREATE VIEW v_sweepable_clean_transfers AS
SELECT
    t.id               AS transfer_id,
    t.app_id           AS app_id,
    a.app_hash_hex     AS app_hash_hex,
    t.receiver_id      AS receiver_id,
    r.salt_hex         AS salt_hex,
    r.address          AS receiver_address,
    t.chain_code       AS chain_code,
    t.token_symbol     AS token_symbol,
    t.token_contract   AS token_contract,
    CAST(EXISTS(SELECT 1 FROM transfers c WHERE c.receiver_id=t.receiver_id AND c.chain_code=t.chain_code
        AND c.token_contract=t.token_contract AND c.status='treasury_only' AND c.swept_at IS NULL) AS INTEGER) AS manual_only,
    t.raw_amount       AS raw_amount,
    t.amount_micro_usd AS amount_micro_usd,
    t.created_at       AS created_at
FROM transfers t
JOIN receiver_addresses r ON r.id = t.receiver_id
JOIN applications a       ON a.id = t.app_id
WHERE t.status IN ('credited', 'below_minimum','treasury_only')
  AND t.kyt_status = 'clean'
  AND t.sweep_batch_id IS NULL
  AND t.swept_at IS NULL
  AND r.quarantined_at IS NULL
  AND NOT EXISTS (
      SELECT 1 FROM transfers u
      WHERE u.receiver_id = t.receiver_id
        AND u.chain_code = t.chain_code
        AND u.token_contract = t.token_contract
        AND u.sweep_batch_id IS NULL
        AND (u.kyt_status != 'clean' OR u.status IN ('manual_review', 'rejected'))
  )
  AND NOT EXISTS (
      SELECT 1 FROM pending_transfers p
      WHERE p.receiver_id = t.receiver_id
        AND p.chain_code = t.chain_code
        AND p.token_contract = t.token_contract
  );

PRAGMA user_version = 1;

-- +goose Down
DROP VIEW IF EXISTS v_sweepable_clean_transfers;
DROP TABLE IF EXISTS system_settings;
DROP TRIGGER IF EXISTS trg_audit_logs_no_delete;
DROP TRIGGER IF EXISTS trg_audit_logs_no_update;
DROP TABLE IF EXISTS audit_logs;
DROP TABLE IF EXISTS admin_sessions;
DROP TABLE IF EXISTS webhook_deliveries;
DROP TABLE IF EXISTS transfers;
DROP TABLE IF EXISTS sweep_batches;
DROP TABLE IF EXISTS pending_transfers;
DROP TABLE IF EXISTS receiver_addresses;
DROP TABLE IF EXISTS payment_orders;
DROP TABLE IF EXISTS payment_links;
DROP TABLE IF EXISTS deposit_accounts;
DROP TABLE IF EXISTS evm_chains;
DROP TABLE IF EXISTS applications;
