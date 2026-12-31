# Security Policy

## Scope & Non-Custodial Disclaimer

PayHex is open-source, self-hosted software. PayHex Contributors do **not** operate hosted payment infrastructure, do **not** custody user funds, and do **not** provide financial or payment services. Operators deploying PayHex are solely responsible for key custody, smart contract verification, infrastructure hardening, and compliance with applicable local laws.

> **Audit Notice**: `contracts/src/PayHex.sol` is intentionally minimal (~150 lines, non-upgradeable) to shrink attack surface, but has not undergone a formal third-party audit. Validate thoroughly on testnets and begin with small amounts before handling significant mainnet volume.

## Privilege Separation & Trust Boundaries

| Key / Credential | Location | Capabilities | Blast Radius if Compromised |
| --- | --- | --- | --- |
| **Safe Multisig Owner** | Offline hardware signers | Update `defaultVault`, per-app `appVaults`, `allowedTokens`, `executors`, `paused` | Controls future sweep destination routing & sweep executor authorization on that chain |
| **Online Executor Key (Optional)** | Server `0600` file (`PAYHEX_EXECUTOR_KEY_FILE`) | Authorized in `VaultRegistry.executors`; pays native gas to call `batchSweep(appHash, token, expectedVault, userSalts[], expectedAmounts[])` | The registry fixes the destination. A compromised executor can initiate sweeps outside gateway screening and spend its gas balance. Revoke it via the registry. |
| **Root Config (`.env`)** | Immutable host env (never in SQLite/R2) | RPC URLs, Safe Owner verify address, deployments manifest, GoPlus KYT keys, `PAYHEX_ENCRYPTION_KEY` | Compromise requires host access; admin panel compromise alone cannot alter RPCs or vaults |
| **Application API Keys** | Merchant backend (SHA-256 hash in SQLite) | Create accounts/orders/links and query own app resources | Scoped strictly to one `app_id`; cannot access treasury or other apps |

## Multi-App & On-Chain Linkability Boundary

One PayHex instance represents **one legal or brand entity**. Multiple apps inside the same instance isolate API keys, webhook secrets, external order namespaces, `appHash`-bound `CREATE2` salts, and optional per-app `appVaults` routing — they do **not** provide cross-app on-chain unlinkability.

Once swept, receiver addresses from different apps in the same instance are linkable on-chain through shared deployment and execution anchors, even when routed to separate `appVaults`:
- Identical `ReceiverDeployer` factory and embedded `Receiver` implementation address in every EIP-1167 clone.
- Identical `VaultRegistry` contract and governing Safe `owner()` (including public `AppVaultUpdated` events).
- Identical `executor` transaction sender (`tx.from`) and shared `Swept` event emitter.
- Shared hosted checkout origin or reverse-proxy TLS certificate if publicly exposed.

If multiple businesses must remain unlinkable to outside observers, run a **dedicated PayHex instance per entity** with:
1. Distinct Safe multisig owners (with zero overlapping underlying signer addresses) and independent `payhex init-chain` contract deployments.
2. Independent gas-funding sources (fund deployers, executors, and Safe signers directly from major exchanges rather than a shared personal wallet) and non-converging vault exit/deposit addresses.
3. Independent hosts, `PAYHEX_ENCRYPTION_KEY` values, SQLite data directories, and backup paths.
4. Private Headless API integration (no public `:8080` exposure; deliver webhooks over each business's own public HTTPS endpoint), or hosted checkout served under each entity's **own root domain** (e.g., `pay.brand-a.com` vs `pay.brand-b.com`, never sibling subdomains of a shared root domain), with the reverse proxy allowing only `/pay/*`, `/l/*`, `/assets/*`, and `/public/v1/*` while blocking `/v1/*` and keeping `:8090` private.

## Reporting Vulnerabilities

Please report security issues privately via GitHub Security Advisories rather than opening a public issue.
