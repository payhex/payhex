# PayHex Integration Guide

PayHex is designed **Headless White-Label First** with an optional hosted checkout UI. Every public API endpoint is defined by the machine-readable OpenAPI 3.1 contract in [`docs/openapi.json`](openapi.json) (also served live at `GET /v1/openapi.json` and interactive docs at `GET /v1/docs`).

---

## 1. Authentication & Idempotency

Create an application inside the Admin Console (`:8090` → **Applications**). PayHex issues:
- An **API Key** (`ph_live_*`) — displayed once; only its SHA-256 hash is stored.
- A **Webhook Signing Secret** (`whsec_*`) — compatible with the [Standard Webhooks](https://www.standardwebhooks.com/) specification.

Send the API key from your backend on every authenticated `/v1/*` request.

```http
Authorization: Bearer ph_live_...
```

Create orders with `POST /v1/payment-orders`, a unique `external_order_id` per application and a decimal string such as `"amount_usd": "24.99"`. The amount must exceed the application’s order tolerance. Optional `metadata` supports up to 32 keys.

Retrying a valid request with the same external ID and amount returns the original order, including its current status. The first request determines metadata, redirect and expiry. A different amount returns `409 Conflict`. Use a fresh order ID for a new purchase.

---

## 2. Standard Webhooks Verification & Zero-Downtime Secret Rotation

Every asynchronous event is delivered via HTTP `POST` with SSRF protection and exponential retry backoff using the official Standard Webhooks headers:

- `webhook-id` — Globally unique deterministic event ID (use this as your consumer idempotency key!)
- `webhook-timestamp` — Unix timestamp in seconds
- `webhook-signature` — `v1,<base64-hmac-sha256>` (during the **24-hour dual-secret rotation grace period**, PayHex emits space-delimited dual signatures `v1,<new_sig> v1,<prev_sig>`, natively accepted by all official Standard Webhooks verifiers so you can roll secrets with zero downtime)

### Uniform Event Envelope & Event Catalog

Every PayHex webhook payload uses the uniform strongly-typed envelope:

```json
{
  "type": "<event_type>",
  "timestamp": "2026-12-28T09:45:00Z",
  "data": { ... }
}
```

| Event Type (`type`) | `webhook-id` Pattern | Trigger |
| --- | --- | --- |
| `deposit.credited` | `evt_dep_<transfer_id>` | Clean transfer credited to a Deposit Account |
| `deposit.below_minimum` | `evt_min_<transfer_id>` | Clean transfer below `min_deposit_micro_usd` (not auto-credited) |
| `deposit.manual_review` | `evt_rev_<transfer_id>` | Screening flagged or unavailable, retired or quarantined address, expired, closed or already-paid order |
| `address.quarantined` | `evt_q_<transfer_id>` | Receiver permanently quarantined after KYT `flagged` hit (or operator rejection with quarantine) |
| `order.partial` | `evt_ord_p_<transfer_id>` | Confirmed partial payment received on an open Payment Order |
| `order.paid` | `evt_ord_paid_<order_id>` | First settlement within tolerance or manual completion of a partially paid order |
| `order.expired` | `evt_ord_exp_<order_id>` | Unpaid Payment Order reached `expires_at` and was automatically closed |
| `webhook.test` | `evt_test_<id>` | Triggered synchronously by **Send Test Webhook** in Admin Console |

Deduplicate deliveries by `webhook-id` and enforce one fulfillment per order ID in your own database. A later overpayment can update the ledger after review. It does not generate another `order.paid`. A partially paid order past expiry retains its paid amount for operator review. Only orders with zero credited payments close automatically and generate `order.expired`.

A merchant can explicitly accept late payments on a closed order. An operator selects the screened transfers, enters a note and chooses **Accept and fulfill**. The selected sum must meet the order amount within tolerance. A single `order.paid` with `manually_completed: true` can therefore follow `order.expired`. Check the current order before fulfillment, including when events arrive out of order.

**Recover to vault only** marks selected funds `treasury_only`. The order stays closed, paid amounts are unchanged and no paid event is sent. A manual sweep moves the funds to the configured vault. Any refund to the buyer is a separate merchant action. Unresolved, quarantined or rejected funds remain ineligible.

#### Exact Payload Examples

**`deposit.credited`** (`manually_approved` is omitted unless approved via manual review):
```json
{
  "type": "deposit.credited",
  "timestamp": "2026-12-28T09:45:00Z",
  "data": {
    "transfer_id": "txf_01J...",
    "deposit_account_id": "dep_01J...",
    "external_user_id": "usr_123",
    "metadata": { "tier": "pro" },
    "chain": "bsc",
    "token_symbol": "USDT",
    "token_contract": "0x55d398326f99059ff775485246999027b3197955",
    "tx_hash": "0x...",
    "log_index": 12,
    "from_address": "0xSenderChecksum...",
    "to_address": "0xReceiverChecksum...",
    "raw_amount": "20000000000000000000",
    "amount_micro_usd": 20000000,
    "amount_usd": "20.00",
    "kyt_status": "clean",
    "manually_approved": true
  }
}
```

**`deposit.below_minimum`**:
```json
{
  "type": "deposit.below_minimum",
  "timestamp": "2026-12-28T09:45:00Z",
  "data": {
    "transfer_id": "txf_01J...",
    "deposit_account_id": "dep_01J...",
    "external_user_id": "usr_123",
    "metadata": {},
    "chain": "bsc",
    "token_symbol": "USDT",
    "token_contract": "0x55d398326f99059ff775485246999027b3197955",
    "tx_hash": "0x...",
    "log_index": 3,
    "from_address": "0xSenderChecksum...",
    "to_address": "0xReceiverChecksum...",
    "raw_amount": "500000000000000000",
    "amount_micro_usd": 500000,
    "amount_usd": "0.50",
    "kyt_status": "clean"
  }
}
```

**`deposit.manual_review`** (`owner_kind` is `"deposit_account"` or `"payment_order"`; `reason` is one of `"kyt_flagged"`, `"kyt_error"`, `"address_quarantined"`, `"address_retired"`, `"order_expired"`, `"order_closed"`, `"order_already_paid"`):
```json
{
  "type": "deposit.manual_review",
  "timestamp": "2026-12-28T09:45:00Z",
  "data": {
    "transfer_id": "txf_01J...",
    "owner_kind": "deposit_account",
    "owner_id": "dep_01J...",
    "external_user_id": "usr_123",
    "metadata": {},
    "chain": "bsc",
    "token_symbol": "USDT",
    "token_contract": "0x55d398326f99059ff775485246999027b3197955",
    "tx_hash": "0x...",
    "log_index": 5,
    "from_address": "0xFlaggedSender...",
    "to_address": "0xReceiverChecksum...",
    "raw_amount": "20000000000000000000",
    "amount_micro_usd": 20000000,
    "amount_usd": "20.00",
    "reason": "kyt_flagged",
    "kyt_status": "flagged"
  }
}
```

**`address.quarantined`** (`new_active_address` is omitted if `owner_kind === "payment_order"` or auto-rotation is disabled):
```json
{
  "type": "address.quarantined",
  "timestamp": "2026-12-28T09:45:00Z",
  "data": {
    "owner_kind": "deposit_account",
    "owner_id": "dep_01J...",
    "external_user_id": "usr_123",
    "quarantined_address": "0xOldChecksum...",
    "new_active_address": "0xNewChecksum...",
    "reason": "chainalysis_ofac_hit",
    "transfer_id": "txf_01J..."
  }
}
```

**`order.partial` / `order.paid` / `order.expired`**:
```json
{
  "type": "order.paid",
  "timestamp": "2026-12-28T09:45:00Z",
  "data": {
    "order_id": "pay_01J...",
    "external_order_id": "ord_9918",
    "status": "paid",
    "metadata": { "plan": "pro_annual" },
    "amount_micro_usd": 49000000,
    "amount_usd": "49.00",
    "paid_micro_usd": 49000000,
    "paid_usd": "49.00",
    "remaining_micro_usd": 0,
    "remaining_usd": "0.00",
    "transfer_id": "txf_01J...",
    "tx_hash": "0x...",
    "chain": "bsc",
    "token_symbol": "USDT"
  }
}
```

**`webhook.test`**:
```json
{
  "type": "webhook.test",
  "timestamp": "2026-12-28T09:45:00Z",
  "data": {
    "app_id": "app_01J...",
    "message": "PayHex Standard Webhooks connectivity test"
  }
}
```

> **Money Precision Rule**: PayHex represents all USD amounts in integer **`micro_usd`** (`1 USD = 1_000_000 micro_usd`, e.g. `$24.99 = 24990000`). Always use `amount_micro_usd` / `paid_micro_usd` (integer arithmetic) when crediting ledgers — never parse floats.

### Copy-Paste Signature Verification (Zero Custom SDK Needed)

#### Go (`github.com/standard-webhooks/standard-webhooks/libraries/go`)

```go
package webhook

import (
	"io"
	"net/http"

	standardwebhooks "github.com/standard-webhooks/standard-webhooks/libraries/go"
)

func HandlePayHexWebhook(secret string) http.HandlerFunc {
	wh, err := standardwebhooks.NewWebhook(secret) // whsec_...
	if err != nil {
		panic(err)
	}
	return func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		if err != nil {
			http.Error(w, "bad body", http.StatusBadRequest)
			return
		}
		if err := wh.Verify(body, r.Header); err != nil {
			http.Error(w, "invalid signature", http.StatusUnauthorized)
			return
		}
		eventID := r.Header.Get("webhook-id")
		// Deduplicate on eventID inside your DB transaction before crediting!
		_ = eventID
		w.WriteHeader(http.StatusOK)
	}
}
```

#### TypeScript / Node.js (`standardwebhooks`)

```ts
import { Webhook } from "standardwebhooks";

const wh = new Webhook(process.env.PAYHEX_WEBHOOK_SECRET!);

export async function handlePayHexWebhook(rawBody: string, headers: Record<string, string>) {
  const envelope = wh.verify(rawBody, {
    "webhook-id": headers["webhook-id"],
    "webhook-timestamp": headers["webhook-timestamp"],
    "webhook-signature": headers["webhook-signature"],
  }) as { type: string; timestamp: string; data: Record<string, unknown> };

  const eventId = headers["webhook-id"];
  // Insert eventId into your processed_webhooks table before crediting
  return { eventId, envelope };
}
```

#### Python (`standardwebhooks`)

```python
import os
from standardwebhooks.webhooks import Webhook

wh = Webhook(os.environ["PAYHEX_WEBHOOK_SECRET"])

def verify_payhex_webhook(raw_body: bytes, headers: dict[str, str]) -> dict:
    norm = {k.lower(): v for k, v in headers.items()}
    envelope = wh.verify(raw_body, {
        "webhook-id": norm["webhook-id"],
        "webhook-timestamp": norm["webhook-timestamp"],
        "webhook-signature": norm["webhook-signature"],
    })
    return envelope
```

#### PHP (Pure Built-in HMAC — Zero Dependencies)

```php
<?php
function verifyPayHexWebhook(string $secret, string $rawBody, array $headers): array {
    $norm = array_change_key_case($headers, CASE_LOWER);
    $id = $norm['webhook-id'] ?? '';
    $ts = $norm['webhook-timestamp'] ?? '';
    $sigHeader = $norm['webhook-signature'] ?? '';
    if ($id === '' || $ts === '' || $sigHeader === '') {
        throw new RuntimeException('Missing Standard Webhooks headers');
    }
    if (!ctype_digit($ts) || abs(time() - (int)$ts) > 300) {
        throw new RuntimeException('Webhook timestamp outside tolerance');
    }
    $key = base64_decode(preg_replace('/^whsec_/', '', $secret), true);
    if ($key === false || $key === '') {
        throw new RuntimeException('Invalid webhook secret');
    }
    $expected = base64_encode(hash_hmac('sha256', "{$id}.{$ts}.{$rawBody}", $key, true));
    foreach (explode(' ', $sigHeader) as $part) {
        [$version, $sig] = array_pad(explode(',', $part, 2), 2, '');
        if ($version === 'v1' && $sig !== '' && hash_equals($expected, $sig)) {
            return json_decode($rawBody, true, 512, JSON_THROW_ON_ERROR);
        }
    }
    throw new RuntimeException('Invalid PayHex webhook signature');
}
```

---

## 3. Mode 1: Headless Deposit Accounts (SaaS & Credit-Ledger Platforms)

Ideal for SaaS platforms and API marketplaces with user credit/balance ledgers where each user receives a permanent, multi-chain EVM deposit address rendered inside your own application UI.

### Step A — Provision or Fetch User Deposit Address

```bash
curl -X POST https://pay.example.com/v1/deposit-accounts \
  -H "Authorization: Bearer ph_live_..." \
  -H "Content-Type: application/json" \
  -d '{"external_user_id": "usr_01J...", "metadata": {"org": "acme"}}'
```

Response:
```json
{
  "id": "dep_01J...",
  "app_id": "app_01J...",
  "external_user_id": "usr_01J...",
  "metadata": { "org": "acme" },
  "address": "0xAbC...1234",
  "quarantined_previous": false,
  "credited_micro_usd": 0,
  "credited_usd": "0.00",
  "chains": [
    {
      "code": "bsc",
      "display_name": "BNB Smart Chain",
      "network_standard": "BEP20",
      "recommended": true,
      "min_confirmations": 15,
      "tokens": [{ "symbol": "USDT", "contract": "0x55d398326f99059ff775485246999027b3197955" }]
    }
  ]
}
```

Render `address` and the returned `chains` directly in your own deposit drawer. **One EVM address works identically across BSC, Arbitrum, Base, and Polygon.**

Only display a nonempty active address with the networks in the current response. A retired address remains part of the account history. New deposits to it require review. A flagged address is permanently quarantined. A screening error requires a successful recheck before credit.

### Step B — Credit Ledger on `deposit.credited` & Handle `address.quarantined`

1. On `deposit.credited`: verify signature → deduplicate on `webhook-id` → atomically credit `data.amount_micro_usd` to `data.external_user_id`.
2. On `address.quarantined`: immediately replace the user's cached deposit address with `data.new_active_address` (when `auto_rotate_on_quarantine` is enabled) and notify compliance if needed.
3. Optional self-service acceleration: wire a "Verify TxHash" button in your UI to `POST /v1/transfers/check` (`{"chain":"bsc","tx_hash":"0x..."}`) so users can check confirmation counts immediately.

---

## 4. Mode 2: Payment Orders (Headless White-Label vs Hosted Checkout)

### Headless White-Label Checkout (Zero Upstream Domain Exposure)

Create an order server-side:

```bash
curl -X POST https://pay.example.com/v1/payment-orders \
  -H "Authorization: Bearer ph_live_..." \
  -H "Content-Type: application/json" \
  -d '{
    "external_order_id": "ord_9918",
    "amount_usd": "49.00",
    "redirect_url": "https://shop.example.com/orders/ord_9918",
    "expires_minutes": 60,
    "metadata": { "plan": "pro_annual" }
  }'
```

The response includes both:
- **`address`**, **`remaining_micro_usd`**, **`chains`**, **`metadata`** — render your own native QR code & countdown directly inside your site, polling `GET /v1/payment-orders/{id}` or waiting for the `order.paid` / `order.expired` webhooks.
- **`checkout_url`** (`https://pay.example.com/pay/{token}`) — present when `hosted_checkout_enabled` is enabled on the app.

Render payment instructions only while `status` is `open`, `expires_at` is in the future, `address` is nonempty and `chains` lists an available network. Clear cached payment instructions when any condition fails. Continue displaying the confirmed balance. A redirect or a buyer-supplied hash alone is insufficient for fulfillment.

`POST /public/v1/checkout/{token}/check-tx` accepts `chain` and `tx_hash`. It only matches the order bound to that token and returns the buyer checkout view. It cannot be used to look up other deposits or internal review data.

### Checkout branding and application scope

Open **Applications & Keys** and choose an application. The internal application name stays in the console. Set the full customer-facing `brand_name`, for example `Acme Pay`. A blank name displays the localized “Checkout” label. The gateway never adds a suffix. Older instances may already have copied the application name into this field. Review saved names before rollout.

The optional `brand_logo_url` must point to a public HTTPS image without embedded credentials. Host a square image on a domain you control. Without a usable logo the page displays the brand initial or a wallet icon. Choose `graphite` (default), `blue` or `indigo` for `brand_accent`. Both the order page and payment links use the current application branding. A missing or inaccessible order has a neutral error page.

The console application selector filters financial metrics, payment activity, review queues, treasury reports, webhook history, search and transfer CSVs. It does not change permissions, chain health, application management, system settings or the public origin. A headless integration controls its own name and appearance.

### Optional Hosted Checkout & Embeddable Iframe

Use `?lang=en`, `?lang=zh-CN` or `?lang=zh-TW` to set the initial language. A link carries the selected language and embed mode into the order. Embedded orders wait for an explicit return action after payment. Standalone orders with a return URL redirect after three seconds.

Redirect buyers directly to `checkout_url` or embed it using `?embed=1`.

```html
<iframe
  src="https://pay.example.com/pay/ptok_...?embed=1"
  width="460"
  height="680"
  style="border: 0; border-radius: 16px;"
  allow="clipboard-write"
></iframe>
```

---

## 5. Mode 3: No-Code Payment Links

Create a reusable link in the Admin Console (**Payment Links**) or via `POST /v1/payment-links`:

```bash
curl -X POST https://pay.example.com/v1/payment-links \
  -H "Authorization: Bearer ph_live_..." \
  -H "Content-Type: application/json" \
  -d '{
    "slug": "pro-annual",
    "title": "Pro Plan (Annual)",
    "amount_usd": "199.00",
    "collect_email": true
  }'
```

Share `https://pay.example.com/l/pro-annual`. Each buyer submission mints a fresh `pay_*` order with its own deterministic address and triggers standard `order.paid` / `order.expired` webhooks.

---

## 6. Read-Only Compliance & Payout Verification Tools

Platforms that manage separate withdrawal or treasury flows can reuse PayHex's Dual Fail-Closed KYT and Quorum RPC infrastructure without giving PayHex any hot withdrawal keys:

### Pre-Withdrawal Address KYT Screening (`POST /v1/kyt/check`)

```bash
curl -X POST https://pay.example.com/v1/kyt/check \
  -H "Authorization: Bearer ph_live_..." \
  -H "Content-Type: application/json" \
  -d '{"chain": "arbitrum", "address": "0xRecipientAddress"}'
```

Returns `{"status": "clean" | "flagged" | "error", "summary": "...", "detail": "..."}`. Treat both `flagged` and `error` as Fail-Closed blocks before approving withdrawals.

### Outbound Payout Receipt Verification (`POST /v1/tx/verify`)

```bash
curl -X POST https://pay.example.com/v1/tx/verify \
  -H "Authorization: Bearer ph_live_..." \
  -H "Content-Type: application/json" \
  -d '{
    "chain": "bsc",
    "tx_hash": "0x...",
    "expected_to": "0xRecipientAddress",
    "expected_token": "USDT",
    "min_micro_usd": 100000000
  }'
```

Confirms finality, recipient match, native contract match, and minimum delivered amount before marking an external payout settled.

---

## 7. Sweeping Funds to Cold Wallets

Use two independently operated RPC providers per deployed chain. PayHex counts one endpoint per registrable domain or normalized IP. Different domain names alone do not establish separate operators. A missing second response blocks verification. Conflicting confirmed evidence during scanning or reconciliation halts the chain for operator review. A read-only verification failure cannot pause scanning. Temporary differences between latest balances or unconfirmed receipts block the current operation. A production network is offered for new payments only after a successful scan within the last five minutes.

Every supported positive transfer to a monitored receiver is screened, including amounts under $1. Screening errors, flagged funds and unresolved balances block the affected receiver from sweep planning. A clean transfer below one microdollar keeps its raw token quantity and does not create a payment event. Monitor provider quotas and scanner delay.

Disabling a network stops new collections and automatic sweeps. Historical monitoring continues. If the scanner is healthy and maintenance freeze is off, an operator can still export an offline batch. A receiver holding any unswept `treasury_only` amount needs manual sweeping for that token on that network.

The contract call is `batchSweep(bytes32 appHash, address token, address expectedVault, bytes32[] userSalts, uint256[] expectedAmounts)`. Each batch targets one application, one token and 1–32 receivers. The registry checks the caller and resolves the vault. Any vault or raw token balance change invalidates the entire transaction. Reconcile new deposits and export a fresh plan before signing again. The contract checks authorization and amounts. KYT decisions are made by the gateway.

- **Zero-Hot-Key Mode (Recommended for High-Value Treasuries)**: Leave `PAYHEX_EXECUTOR_KEY_FILE` unset. Export Safe Transaction Builder JSON from the Admin Console (**Treasury → Export Safe Batch**) or CLI:
  ```bash
  payhex sweep-offline --chain bsc --token USDT --safe-json > safe-batch.json
  ```
  Balance mismatches are skipped. In `--safe-json` mode diagnostics and the continuation cursor go to stderr. For large groups, run the same command with `--app <app_id> --token <symbol> --after <receiver_id>` to continue. Verify the plan and current quarantine status immediately before signing. A previously exported file cannot be revoked by a later database change.

  Execute one batch per transaction. After confirmation, wait for the scanner to cover that block. In Treasury select the network and submit the transaction hash. PayHex matches `Swept` logs to the configured deployer, application, token, current vault, distinct receivers and exact amounts. It includes only eligible transfers before each event in block and log order. For same-chain quarantines (KYT or manual), PayHex verifies the sweep preceded the quarantine transfer in block and log order; cross-chain quarantines fail closed unless explicitly confirmed with an audit note proving historical order (quarantine is never cleared). If the vault has changed since execution, stop and investigate the discrepancy.
- **Automated Gas-Only Mode**: Mount a `0600` private key file containing only small native gas balance via `PAYHEX_EXECUTOR_KEY_FILE`, and authorize its address in `VaultRegistry` via `setExecutor(executorAddress, true)` (included automatically in Safe Governance JSON generated by `payhex init-chain --executor <ADDR>` or downloadable from **System → On-chain contract root-of-trust**). The executor can initiate sweeps to the registered vault. Protect this key because it controls sweep timing. Automatic sweeps trigger solely on the configured USD threshold (pure zero-micro-USD dust receivers never trigger auto-sweeps), prioritize highest-value receivers, verify dual-RPC `latest == pending` executor nonce against local ledger history before signing, persist reservations before broadcast, and permit one pending automatic batch per chain. A missing receipt or mismatched event leaves it pending. Inspect the batch and recheck the original hash or supply a verified replacement with the same sender and nonce. A confirmed on-chain revert releases reservations. There is no automatic rebroadcast.
- **Per-App Cold Wallet Override**: To route one application's funds to a dedicated cold treasury vault, execute `setAppVault(appHash, dedicatedVault)` on `VaultRegistry` from your Safe multisig (see [`contracts/script/Govern.s.sol`](../contracts/script/Govern.s.sol)) and verify the live resolution under **Applications → App Settings → On-Chain Resolved Vaults**.

### Reconciling a replacement

The admin console shows `pending`, `confirmed` or `voided`. A voided batch has a reason of `reverted` or `superseded`. Register a replacement using the confirmed hash and an audit note. Both providers must agree on the same chain, sender, nonce, canonical block and transaction evidence. The scanner must have covered that block.

A replacement with matching sweep events settles the reservations. For a successful cancellation, the replacement must have a recipient, empty input and no logs at all. PayHex verifies the original reservations and checks each reserved receiver's live on-chain balance against the full sum of all unswept ledger transfers on that receiver (including post-reservation deposits, 1-wei dust, or quarantined deposits), releasing only the batch reservation while preserving permanent receiver quarantine. It retains both hashes. Missing, ambiguous or inconsistent evidence leaves the reservations pending. Do not rebroadcast on a timeout.

### Recovery after conflicting network evidence

Stop the service, save a consistent backup, compare independent block hashes, receipts, ledger entries and delivered events. Resolve any differences with the merchant before resuming. Run `payhex reset-cursor --chain <code> --block <verified-height> --note "<incident reference>"` on the affected chain only. Restart and verify scan progress. A cursor reset does not undo credits, fulfillment or previous notifications.
