# PayHex

**English** | [简体中文](README.zh-CN.md)

**Self-hosted, KYT-first, non-custodial EVM stablecoin payment gateway in a single zero-CGO binary.**

PayHex lets SaaS platforms, developer APIs, and independent merchants accept native **USDT & USDC** across **BNB Smart Chain (BEP20)**, **Arbitrum One**, **Base**, and **Polygon PoS** — with **zero custody**, **zero hot spending keys required**, **cryptographic per-app vault isolation**, **on-chain executor sweep authorization**, and **Fail-Closed KYT black-U quarantine**.

---

## Why PayHex?

- **Single Static Binary (`Go 1.27` + Zero-CGO `SQLite WAL` + Embedded React 19 UI)** — No PostgreSQL, no Redis, no message broker, no logging sidecar. Strictly 5 unidirectional Go layers (`kit` → `store` → `gateway` ← `adapter/*` / `worker` / `httpapi`), runs on a single 1 vCPU VPS or Docker container, with built-in Webhook / Telegram severity-split alerting and optional [Litestream](deploy/litestream.yml) continuous backup to Cloudflare R2.
- **Pure `CREATE2 + EIP-1167` Non-Custodial Sweeps + Executor Auth** — Every receiver address is deterministically predicted off-chain across all 4 EVM chains with `appHash = keccak256(app_id)` cryptographically bound into the CREATE2 salt (`keccak256(abi.encode(appHash, userSalt))`). `ReceiverDeployer.batchSweep` enforces `VaultRegistry.canSweep(msg.sender)` on-chain (blocking unauthorized KYT front-run sweeping) and routes funds **strictly** to the cold wallet / Safe multisig registered in `VaultRegistry`.
- **Zero-Hot-Key Mode or Optional Gas-Only Auto Sweep** — Leave `PAYHEX_EXECUTOR_KEY_FILE` empty to run **100% zero private keys** on the server, export Safe Transaction Builder JSON (`payhex sweep-offline --safe-json`, up to 32 addresses in 1 tx), and reconcile offline sweeps with a single `tx_hash`. Or supply an authorized small gas-only executor key for persist-before-broadcast automated sweeping.
- **Three Native Business Models (Headless White-Label First)**:
  1. **Deposit Accounts (`dep_*`)** — Long-lived user deposit addresses with `metadata` passthrough, automatic multi-chain crediting, and automatic address rotation on KYT quarantine.
  2. **Payment Orders (`pay_*`)** — Fixed-amount checkout orders supporting **Headless White-Label API** (render address/QR in your own UI with zero upstream domain exposure), `metadata` passthrough, automatic expiration (`order.expired` webhook), plus an optional hosted checkout page (`/pay/{token}`, `?embed=1`).
  3. **Payment Links (`lnk_*`)** — Reusable no-code payment pages (`/l/{slug}`) with fixed or buyer-entered amounts.
- **Compliance & Integrity First**:
  - **Code-Pinned 4 Chains × 6 Native Stablecoins** (`BSC BEP20 USDT`, `Arbitrum USDT/USDC`, `Base USDC`, `Polygon USDT/USDC`) — official token contracts and confirmation thresholds live as immutable Go constants, never editable in the admin UI.
  - **Two independent RPC providers per deployed chain** — The scanner checks confirmed logs and block hashes. Conflicting evidence halts the affected chain for review. A successful scan within five minutes is required for new payments.
  - **Dual KYT and permanent quarantine** — PayHex screens all supported positive deposits with Chainalysis Sanctions Oracle and GoPlus, including deposits under $1. An unavailable check places the payment in review. A flagged result permanently excludes the receiver from sweep planning.
  - **Uniform Standard Webhooks + 24h Zero-Downtime Secret Rotation** — Strongly-typed `{"type","timestamp","data"}` envelope with 24-hour dual-signature (`v1,<new> v1,<prev>`) rotation grace period.
  - **Read-Only Compliance Utilities** — `POST /v1/kyt/check` and `POST /v1/tx/verify` for screening outbound withdrawals and verifying payout receipts without touching hot keys.
- **Physical Dual-Port Security** — `:8080` serves public `/v1/*` OpenAPI + hosted checkout (`/pay/*`, `/l/*`) with **physically zero `/admin` routes**. `:8090` (or a `unix://` socket) serves the 10-domain orthogonal Admin Console strictly bound to `127.0.0.1` by default (expose via Cloudflare Tunnel + Access or SSH tunnel).

---

## Supported Networks & Native Stablecoins

| Network | Chain ID | Recommended | Native Tokens (Code-Pinned) | Min Confirmations |
| --- | ---: | :---: | --- | ---: |
| **BNB Smart Chain (BEP20)** | `56` | Default | `USDT` | `15` |
| **Arbitrum One** | `42161` | | `USDT`, `USDC` | `120` |
| **Base** | `8453` | | `USDC` | `15` |
| **Polygon PoS** | `137` | | `USDT`, `USDC` | `64` |

---

## Quick Start (Zero-Cost Local Demo in 60 Seconds)

Run PayHex locally with simulated transfers, a pre-seeded demo application, a live checkout order, and a payment link — no RPC keys or real funds required:

```bash
# 1. Build embedded frontends & single static Go binary
pnpm install && pnpm gen:api-types && pnpm build
CGO_ENABLED=0 go build -C backend -o ../payhex ./cmd/payhex

# 2. Launch local dev mode
./payhex dev
```

The demo uses an in-memory database, simulated payments and loopback listeners by default. Restarting clears the demo. Never send real funds to demo addresses.

Once started:
- **Admin Console (`:8090`)**: `http://127.0.0.1:8090` (default dev login: `admin@payhex.local` / `payhex-dev`)
- **OpenAPI 3.1 Interactive Docs (`:8080`)**: `http://127.0.0.1:8080/v1/docs` (`GET /v1/openapi.json`)
- **Demo Payment Link (`:8080`)**: `http://127.0.0.1:8080/l/pro-plan`
- **Simulate an Instant On-Chain Payment (Dev Mode Only)**:
  ```bash
  curl -X POST http://127.0.0.1:8080/public/v1/dev/simulate-payment \
    -H 'Content-Type: application/json' \
    -d '{"to_address":"<ORDER_OR_DEPOSIT_ADDRESS>","chain":"bsc","token":"USDT","amount_usd":"20.00"}'
  ```
  Pass `"flagged": true` to test Fail-Closed KYT quarantine and manual review in real time.

---

## Production Deployment (Docker Single Container)

> **Before deploying** — This is a fresh 1.0 schema and contract build. The sweep ABI, deterministic deployment and receiving addresses have changed. Preserve any previous database, manifest and issued address inventory. Verify balances and pending transactions before switching. Preview with a separate `--out` path and Safe directory. See the [release checklist](docs/OPTIMIZATION.md).

### 1. Deploy Immutable `CREATE2` Contracts (Zero Foundry Required!)

PayHex embeds the reproducibly compiled `PayHex.sol` creation bytecode (verified against source SHA-256). Use your hardware wallet or cross-chain Safe multisig as `PAYHEX_SAFE_OWNER` and default cold vault:

```bash
# Step A — Offline deterministic preview & deployments.json + Safe governance batches:
payhex init-chain \
  --owner 0xYourSafeMultisig \
  --vault 0xYourColdVault \
  --executor 0xOptionalGasOnlyExecutor \
  --safe-dir ./safe-batches \
  --out ./deployments.json

# Step B — Headless pure-Go broadcast across all configured RPC chains (zero Foundry required):
payhex init-chain \
  --owner 0xYourSafeMultisig \
  --vault 0xYourColdVault \
  --executor 0xOptionalGasOnlyExecutor \
  --deployer-key-file ./tmp-gas.key \
  --safe-dir ./safe-batches \
  --out ./deployments.json \
  --broadcast
```

If `--owner` is a Safe multisig, drag the generated `safe-governance-<chain>.json` files into Safe Transaction Builder to whitelist native USDT/USDC and (optionally) authorize your gas-only sweep executor in one atomic batch. Once running, **System → On-chain contract root-of-trust** in the Admin Console provides live read-only verification of owner, implementation, token whitelists, and executor authorization plus one-click Safe Governance JSON export. (Foundry users can also deploy directly via [`contracts/script/Deploy.s.sol`](contracts/script/Deploy.s.sol) and govern via [`contracts/script/Govern.s.sol`](contracts/script/Govern.s.sol).)

### 2. Configure Immutable `.env`

```bash
cp .env.example .env
# Generate 32-byte master key for encrypting per-app webhook secrets:
openssl rand -hex 32
# For local_totp admin auth (2FA TOTP is MANDATORY in production):
payhex init-admin --email admin@example.com --password 'your-strong-password'
```

Mount `deployments.json` (read-only) in `docker-compose.yml`, verify configuration, on-chain ownership, and executor authorization before serving traffic:

```bash
payhex check-config
docker compose up -d
```

Optional production enhancements (zero changes to the core binary):
- **Continuous SQLite WAL Replication to Cloudflare R2**:
  `PAYHEX_LITESTREAM=true docker compose --profile r2 up -d`
- **Native Severity-Split Alerting (P0/P1 Urgent vs P2 Normal)**:
  Configure `PAYHEX_ALERT_WEBHOOK_URL` and/or `PAYHEX_TELEGRAM_BOT_TOKEN` + chat IDs in `.env`.

### 3. Multi-Entity vs. Multi-App Topology

- **One entity, multiple products → Create multiple Apps in one instance**: Share one contract suite, Safe multisig, and Admin Console while isolating API keys, webhooks, order namespaces, and optional per-app `VaultRegistry.setAppVault` destinations.
- **Separate businesses that must not be linked → Deploy one isolated instance per entity**: Run separate hosts, databases, Safe owners (with distinct signers), `payhex init-chain` deployments, exchange-funded gas wallets, and vault exit addresses.
- **Domain & reverse-proxy hygiene**: Prefer private Headless API access (keep `:8080` off the public internet; deliver webhooks to each business's existing public HTTPS endpoint). If exposing hosted checkout, bind each entity to a subdomain under its **own root domain** (e.g., `pay.brand-a.com` vs `pay.brand-b.com`, never sibling subdomains of one root domain), allow only `/pay/*`, `/l/*`, `/assets/*`, and `/public/v1/*` publicly (return `404` on `/v1/*`), and never expose `:8090` publicly. See [ADR-010](docs/DECISIONS.md) and [SECURITY.md](SECURITY.md#multi-app--on-chain-linkability-boundary).

---

## Operating a live gateway

Use **Compliance** to choose whether to fulfill a closed order or recover late funds to the vault. Recovery requires a manual sweep and leaves fulfillment to the merchant. Disabling a network stops new payments and automatic sweeping while preserving monitoring and manual exit. See [late payments and recovery](docs/INTEGRATION.md).

**Branding upgrade for existing installations.** For a database created by this repository’s `00001_init.sql`, stop the server, take a consistent backup and test `payhex migrate-db --data-dir <restored-directory>` on the restored copy. Verify the copy before upgrading the original directory with the server stopped. The command adds the checkout accent with a graphite default and preserves saved names. Review [checkout branding](docs/INTEGRATION.md#checkout-branding-and-application-scope) before reopening checkout. New installations apply this schema at initialization.

Run `payhex verify-db --data-dir <restored-directory>` against a consistent backup. Compare the application, receiver, transfer and pending batch counts to your inventory. The command never creates or upgrades a database. Configure forwarded client identity only for a controlled proxy as described in [the environment example](.env.example).

## CLI Reference

| Command | Purpose |
| --- | --- |
| `payhex serve` | Start production dual-port servers (`:8080` public/API, `127.0.0.1:8090` / `unix://` admin) |
| `payhex dev` | Start local sandbox mode with demo app, payment link, and transfer simulator |
| `payhex init-chain` | Zero-Foundry deterministic CREATE2 deployment (`--broadcast`), `deployments.json` & Safe governance JSON generator |
| `payhex check-config` | Validate `.env`, on-chain `VaultRegistry` owner/impl/executor auth, and DB CREATE2 consistency |
| `payhex migrate-db --data-dir <directory>` | Apply the checkout branding migration offline to an existing v1 database |
| `payhex verify-db` | Run offline SQLite integrity check & financial invariant verification |
| `payhex rekey` | Offline single-transaction rotation of `PAYHEX_ENCRYPTION_KEY` + WAL truncate |
| `payhex sweep-offline` | Export clean `batchSweep` calldata or `--safe-json` Safe Transaction Builder file |
| `payhex reset-cursor` | Audited recovery of a chain scan cursor after a `CHAIN_REORG` circuit breaker halt |
| `payhex init-admin` | Generate Argon2id password hash + mandatory 160-bit 2FA TOTP secret & `otpauth://` URI |

---

## Documentation

- [**Integration Guide**](docs/INTEGRATION.md) — Headless Deposit Accounts, White-Label Orders, Hosted Checkout (`?embed=1`), Standard Webhooks verification (Go / TypeScript / Python / PHP) with 24h dual-secret rotation, and Compliance Tools (`/v1/kyt/check`, `/v1/tx/verify`).
- [**Architecture & Decisions**](docs/DECISIONS.md) — Deep dive into 5-layer unidirectional Go architecture, `CREATE2` salt binding, `VaultRegistry.canSweep`, SQLite WAL invariants, RPC Quorum, and deliberate non-goals.
- [**OpenAPI 3.1 Specification**](docs/openapi.json) — Machine-readable contract generated directly from Go Huma v2 handlers.
- [**Security Policy**](SECURITY.md) — Vulnerability disclosure and threat model boundaries.

---

## License & Non-Custodial Notice

- Application backend, frontend, and tooling: **Apache-2.0** ([`LICENSE`](LICENSE), [`NOTICE`](NOTICE))
- Smart contracts under `contracts/`: **MIT** ([`contracts/LICENSE-MIT`](contracts/LICENSE-MIT))

PayHex is non-custodial open-source software. Operators self-host the software, control their own RPC providers and hardware/Safe cold wallets, and are solely responsible for compliance with applicable laws and regulations in their jurisdiction.
