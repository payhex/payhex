// Run from the workspace root after pnpm build, with Playwright available to Node.
// No real chain, merchant endpoint or authenticated browser is used.
const { chromium, webkit } = require("playwright");
const assert = require("node:assert/strict");
const path = require("node:path");
const output = process.env.PAYHEX_SCREENSHOTS;
const now = Date.now();
const at = (minutes) => new Date(now - minutes * 60000).toISOString();
const app = {
  id: "app_fulfill",
  name: "Fulfill",
  brand_name: "Fulfill",
  brand_accent: "blue",
  status: "active",
  hosted_checkout_enabled: true,
};
const apps = [app, { ...app, id: "app_atlas", name: "Atlas" }];
const chains = [
  ["bsc", "BNB Smart Chain", "BEP20", 56, ["USDT"]],
  ["arbitrum", "Arbitrum One", "Arbitrum", 42161, ["USDT", "USDC"]],
  ["base", "Base", "Base", 8453, ["USDC"]],
  ["polygon", "Polygon PoS", "Polygon", 137, ["USDT", "USDC"]],
].map(([code, display_name, network_standard, chain_id, tokens]) => ({
  code,
  display_name,
  network_standard,
  chain_id,
  enabled: true,
  quorum_active: true,
  rpc_configured: 2,
  payable: true,
  last_scanned_block: 48125130,
  estimated_arrival: "约 1 分钟",
  recommended: code === "bsc",
  min_confirmations: 15,
  exchange_network_hint: network_standard,
  tokens: tokens.map((symbol) => ({ symbol, contract: "0x" + "0".repeat(40), decimals: 6 })),
}));
const address = "0xDEMO00000000000000000000000000000000DEMO";
const baseOrder = {
  ...app,
  brand_logo_url: "",
  simulation: false,
  order_id: "pay_demo",
  status: "open",
  expired: false,
  address,
  amount_usd: "25.00",
  paid_usd: "0.00",
  remaining_usd: "25.00",
  expires_at: at(-15),
  pending_transfers: [],
  chains,
};
const transfers = [128, 350, 99, 50, 189, 70, 251, 89, 300, 142].map((amount, i) => ({
  id: "txf_demo_" + i,
  app_id: apps[i % 2].id,
  tx_hash: "0x" + String(i).repeat(64),
  log_index: 1,
  block_number: 48125000 + i,
  owner_kind: "deposit_account",
  owner_id: "dep_demo_" + i,
  chain_code: chains[i % 4].code,
  token_symbol: i % 4 === 2 ? "USDC" : "USDT",
  from_address: address,
  to_address: address,
  created_at: at(i * 7 + 1),
  credited_at: i % 3 === 1 ? undefined : at(i * 7 + 1),
  amount_usd: amount + ".00",
  amount_micro_usd: amount * 1e6,
  status: i % 3 === 1 ? "manual_review" : "credited",
  manual_reason: i % 3 === 1 ? "address_retired" : "",
  kyt_status: "clean",
  can_approve: i % 3 === 1,
  kyt_summary: "",
  kyt_detail_json: '{"result":"clean"}',
}));
const events = transfers.map((tx, i) => ({
  id: "whd_" + i,
  app_id: tx.app_id,
  event_type: tx.can_approve ? "deposit.manual_review" : "deposit.credited",
  event_id: "evt_dep_" + tx.id,
  status: i > 7 ? "exhausted" : "delivered",
  created_at: tx.created_at,
  updated_at: tx.created_at,
  attempts: 1,
  last_http_status: i > 7 ? 503 : 200,
  payload_json: JSON.stringify({ data: { transfer_id: tx.id } }),
}));
const errors = [];
async function setup(browser, site, w, h, lang = "zh-CN") {
  const page = await browser.newPage({ viewport: { width: w, height: h }, locale: lang });
  page.setDefaultTimeout(4500);
  page.on("pageerror", (e) => errors.push(e.message));
  const state = {
    requests: [],
    order: { ...baseOrder },
    queue: transfers.filter((t) => t.can_approve).reverse(),
    fail: false,
  };
  await page.route("**/*", async (route) => {
    const u = new URL(route.request().url()),
      p = u.pathname,
      q = u.searchParams;
    if (u.hostname !== "preview.test") return route.abort();
    if (/^\/(public|admin)\/v1\//.test(p)) {
      state.requests.push(p + u.search);
      let json = { data: [], has_more: false, total: 0 };
      if (p.endsWith("/auth/me")) json = { authenticated: true, email: "ops@example.test", mode: "local_totp" };
      if (p.endsWith("/search")) json = { transfers: transfers.slice(0, 2), orders: [], deposit_accounts: [] };
      if (p.endsWith("/apps")) json = { data: apps };
      if (p.endsWith("/overview"))
        json = {
          chains,
          today_credited_micro_usd: 12480000000,
          active_apps: 2,
          pending_reviews: state.queue.length,
          oldest_review_at: at(42),
          unswept_clean_micro_usd: 3280000000,
          quarantined_addresses: 0,
          today_credited_count: 96,
          attention_sweeps: 1,
          exhausted_webhooks: 2,
        };
      if (p.endsWith("/transfers")) json.data = transfers.slice(0, Number(q.get("limit")));
      if (p.endsWith("/transfers/reviews")) json.data = state.queue;
      if (p.endsWith("/activity")) {
        const i = transfers.findIndex((t) => p.includes("/" + t.id + "/"));
        json = { transfer: transfers[i], reviews: [], notifications: [events[i]] };
      }
      if (p.endsWith("/approve")) {
        const id = p.split("/").at(-2);
        json = { ...state.queue.find((t) => t.id === id), status: "credited" };
        state.queue = state.queue.filter((t) => t.id !== id);
      }
      if (p.endsWith("/webhooks"))
        json.data = q.has("delivery_id") ? events.filter((n) => n.id === q.get("delivery_id")) : events.slice(2);
      if (p.endsWith("/payment-orders"))
        json.data = transfers.map((tx, i) => ({
          ...baseOrder,
          app_id: tx.app_id,
          id: "pay_" + i,
          external_order_id: "INV-2041-" + i,
          created_at: tx.created_at,
          paid_micro_usd: 10000000,
          amount_micro_usd: 25000000,
        }));
      if (p.endsWith("/deposit-accounts"))
        json.data = transfers.map((tx, i) => ({
          id: tx.owner_id,
          app_name: "Fulfill",
          external_user_id: "User-" + i,
          credited_micro_usd: tx.amount_micro_usd,
          active_address: address,
          quarantined_count: 0,
          created_at: tx.created_at,
        }));
      if (p.endsWith("/sweeps/batches"))
        json.data = [
          {
            id: "sw1",
            status: "pending",
            mode: "auto",
            token_symbol: "USDT",
            chain_code: "bsc",
            item_count: 3,
            total_micro_usd: 4000000,
            created_at: at(8),
            needs_attention: true,
          },
        ];
      if (p.includes("/checkout/")) {
        if (state.fail) return route.fulfill({ status: 503, json: {} });
        json = state.order;
      }
      return route.fulfill({ json });
    }
    const file = path.join("backend/internal/webui/dist", site, p.startsWith("/assets/") ? p : "index.html");
    await route.fulfill({ path: file });
  });
  const go = async (p) => {
    await page.goto("https://preview.test" + p);
    await page.waitForTimeout(240);
  };
  const shot = async (n) => {
    if (output) {
      await page.waitForTimeout(140);
      await page.screenshot({ path: path.join(output, n + ".png") });
    }
  };
  const fit = async () =>
    assert(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 1), "overflow " + page.url());
  return { page, state, go, shot, fit };
}
async function admin(browser) {
  const { page: p, state, go, shot, fit } = await setup(browser, "admin", 1440, 960);
  await go("/");
  await p.waitForSelector(".task-list");
  await shot("Overview");
  await p.locator(".task-list a").nth(1).click();
  await p.waitForSelector("[data-record]");
  assert(state.requests.some((x) => x.includes("status=needs_attention")));
  await p.keyboard.press("Control+k");
  await p.locator("[role=dialog] input").fill("demo");
  await p.waitForSelector("[role=dialog] button:has-text('USDT')");
  await p.keyboard.press("ArrowDown");
  await p.keyboard.press("Enter");
  await p.waitForSelector(".work-panel .activity");
  assert.match(p.url(), /inspect=txf_demo_0/);
  await go("/transfers");
  await p.locator("tr[data-record] td[data-field=primary]").first().click();
  await p.waitForSelector(".work-panel .activity li");
  await shot("Transfers");
  const before = await p.locator(".work-panel").boundingBox();
  const handle = await p.getByRole("separator").boundingBox();
  await p.mouse.move(handle.x + 5, handle.y + 15);
  await p.mouse.down();
  await p.mouse.move(handle.x - 45, handle.y + 15);
  await p.mouse.up();
  await p.waitForFunction((w) => document.querySelector(".work-panel").offsetWidth > w, before.width);
  await p.locator("[data-record]").first().focus();
  await p.keyboard.press("ArrowDown");
  await p.waitForURL(/inspect=txf_demo_1/);
  await p.waitForSelector("[data-record=txf_demo_1][aria-selected=true]");
  await p.keyboard.press("Escape");
  assert.equal(await p.evaluate(() => document.activeElement.dataset.record), "txf_demo_1");
  await p.keyboard.press("Enter");
  await p.reload();
  await p.waitForSelector(".work-panel .activity");
  await p.locator(".activity a").click();
  await p.waitForSelector(".work-panel pre");
  assert.match(p.url(), /inspect=whd_1/);
  assert(state.requests.some((x) => x.includes("delivery_id=whd_1")));
  await p.locator(".work-panel a").first().click();
  await p.waitForSelector(".work-panel .activity");
  await p.locator(".console-scope select").selectOption("app_fulfill");
  await p.waitForSelector(".work-panel", { state: "hidden" });
  assert(!p.url().includes("inspect="));
  await p.locator(".console-scope select").selectOption("");
  await go("/compliance/reviews");
  await p.locator("tr[data-record] td[data-field=primary]").first().click();
  await p.waitForSelector(".work-panel footer button");
  await shot("Reviews");
  await p.locator(".work-panel footer button").first().click();
  await p.waitForSelector("[role=dialog]");
  assert(!state.requests.some((x) => x.includes("/approve")));
  await p.locator("[role=dialog] form input:not([type=checkbox])").fill("test operator review");
  await p.locator("[role=dialog] button[type=submit]").click();
  await p.waitForURL(/inspect=txf_demo_4/);
  const minInput = p.locator(".review-filters input").first();
  await minInput.click();
  await minInput.fill("12.50");
  await p.waitForTimeout(260);
  assert(state.requests.some((x) => x.includes("min_micro_usd=12500000")));
  assert.equal(await p.evaluate(() => document.activeElement?.tagName), "INPUT");
  await p.setViewportSize({ width: 390, height: 844 });
  for (const url of [
    "/",
    "/transfers",
    "/orders",
    "/accounts",
    "/webhooks",
    "/compliance/reviews",
    "/treasury/history",
    "/apps",
    "/system",
  ]) {
    await go(url);
    await fit();
    if (url === "/") await shot("MobileOverview");
    if (url === "/transfers") await shot("Mobile");
    if (await p.locator("tr[data-record]").count()) {
      await p.locator("tr[data-record] td[data-field=primary]").first().click();
      await p.waitForSelector("[role=dialog]");
      await fit();
      if (url === "/transfers") await shot("MobileDetail");
      await p.keyboard.press("Escape");
      await p.waitForSelector("[role=dialog]", { state: "hidden" });
    }
  }
  await p.setViewportSize({ width: 1280, height: 830 });
  await p.evaluate(() => localStorage.setItem("payhex_admin_locale", "en"));
  await go("/transfers?inspect=txf_demo_0");
  await p.waitForSelector(".activity");
  await shot("English");
  await fit();
  await p.close();
}
async function checkout(browser) {
  const { page: p, state, go, shot, fit } = await setup(browser, "checkout", 390, 844);
  await go("/pay/demo");
  await p.waitForSelector(".pay-action");
  await fit();
  assert(!(await p.locator("body").innerText()).includes(address));
  await p.locator(".pay-action").click();
  await p.waitForSelector(".pay-qr");
  await shot("Pay");
  await fit();
  await p.locator(".pay-qr").click();
  await p.waitForSelector(".expanded-qr");
  await fit();
  await p.keyboard.press("Escape");
  await p.setViewportSize({ width: 320, height: 568 });
  await p.locator(".pay-qr").evaluate((el) => el.blur());
  await fit();
  await shot("Short");
  await p.locator(".pay-qr").click();
  await p.waitForSelector(".expanded-qr");
  state.order = { ...baseOrder, pending_transfers: [{ chain_code: "bsc", confirmations: 1, min_confirmations: 15 }] };
  await p.waitForSelector(".pay-progress", { timeout: 6500 });
  assert.equal(await p.locator(".pay-anchor, .pay-qr, .expanded-qr").count(), 0);
  for (const over of [{ status: "paid", paid_usd: "25.00" }, { expired: true }, { status: "closed" }]) {
    state.order = { ...baseOrder, ...over };
    await go("/pay/demo");
    await p.waitForSelector(".pay-status");
    assert.equal(await p.locator(".pay-anchor, .pay-qr").count(), 0);
  }
  state.order = { ...baseOrder, remaining_usd: "15.00", paid_usd: "10.00" };
  await go("/pay/demo");
  await p.locator(".pay-action").click();
  await p.waitForSelector(".pay-qr");
  assert.match(await p.locator(".pay-amount").innerText(), /15\.00/);
  await p.setViewportSize({ width: 360, height: 415 });
  await p.evaluate(() => window.scrollTo(0, 0));
  await p.waitForSelector(".is-docked");
  await shot("Dock");
  await fit();
  await p.evaluate(() => document.querySelector(".pay-anchor").scrollIntoView({ block: "center" }));
  await p.waitForSelector(".is-docked", { state: "hidden" });
  state.fail = true;
  await p.waitForSelector(".pay-status", { timeout: 6500 });
  assert.equal(await p.locator(".pay-anchor,.pay-qr").count(), 0);
  state.fail = false;
  await go("/pay/demo?embed=1");
  await p.locator(".pay-action").click();
  await p.waitForSelector(".pay-qr");
  assert.equal(await p.locator(".is-docked").count(), 0);
  await p.close();
}
(async () => {
  const browser = await (process.env.WK ? webkit : chromium).launch();
  try {
    await admin(browser);
    await checkout(browser);
    assert.deepEqual(errors, []);
    console.log("Passed", browser.browserType().name());
  } finally {
    if (errors.length) console.error(errors);
    await browser.close();
  }
})().catch((e) => {
  console.error(e);
  process.exitCode = 1;
});
