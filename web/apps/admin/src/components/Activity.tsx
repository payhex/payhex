import { useQuery } from "@tanstack/react-query";
import { Link } from "react-router";
import { ChevronRight } from "lucide-react";
import { CopyButton } from "@payhex/ui";
import { formatTimestamp, shortHash } from "@payhex/shared";
import { adminApi, unwrap, type TransferView } from "../lib/client";
import { useAdminI18n } from "../lib/i18n";
import { useAppScope } from "../lib/scope";
import { QueryFailure } from "./QueryFailure";

export function useActivity(id: string) {
  const appId = useAppScope();
  return useQuery({
    queryKey: ["admin-activity", appId, id],
    enabled: Boolean(id),
    retry: false,
    queryFn: async () =>
      unwrap(
        await adminApi.GET("/admin/v1/transfers/{id}/activity", {
          params: { path: { id }, query: { app_id: appId || undefined } },
        }),
      ),
    refetchInterval: (query) =>
      query.state.data?.notifications?.some((n) => n.status === "pending") ||
      query.state.data?.transfer.status === "manual_review"
        ? 15000
        : false,
  });
}

export function waitTime(at: string, locale: string) {
  const minutes = Math.max(0, Math.floor((Date.now() - Date.parse(at)) / 60000));
  if (!Number.isFinite(minutes)) return "—";
  const zh = locale === "zh-CN";
  if (!minutes) return zh ? "不足 1 分钟" : "<1 min";
  const hours = Math.floor(minutes / 60);
  return (
    (hours ? hours + (zh ? " 小时 " : "h ") : "") +
    (minutes % 60 || !hours ? (minutes % 60) + (zh ? " 分钟" : "m") : "")
  );
}

type Step = { label: string; at: string; detail?: string; tone?: "warn" | "danger" | "ok"; link?: string };
export function Activity({ query, tx }: { query: ReturnType<typeof useActivity>; tx: TransferView }) {
  const { t, locale, formatStatus } = useAdminI18n();
  const zh = locale === "zh-CN";
  if (query.isError) return <QueryFailure query={query} />;
  if (!query.data) return <p role="status">{t.loading}</p>;
  const { notifications, reviews } = query.data;
  const actions: Record<string, string> = {
    "transfers.approve": t.approve,
    "transfers.reject": t.reject,
    "transfers.recheck_kyt": t.recheckKyt,
    "orders.fulfill": t.st_paid,
    "orders.recover": t.st_treasury_only,
    "orders.force_mark_paid": t.forceMarkPaid,
  };
  const events: Record<string, string> = {
    "order.paid": zh ? "订单已付款" : "Order paid",
    "order.partial": zh ? "订单部分付款" : "Partial payment",
    "order.expired": zh ? "订单已过期" : "Order expired",
    "deposit.manual_review": zh ? "转入审核" : "Review requested",
    "deposit.credited": zh ? "充值入账" : "Deposit credited",
    "deposit.below_minimum": t.st_below_minimum,
    "address.quarantined": zh ? "地址已隔离" : "Address quarantined",
  };
  const steps: Step[] = [
    {
      label: zh ? "链上已确认" : "Confirmed on chain",
      at: tx.created_at,
      detail: tx.chain_code.toUpperCase() + " · #" + tx.block_number,
      tone: "ok",
    },
  ];
  for (const r of reviews ?? [])
    steps.push({
      label: actions[r.action] ?? r.action,
      detail: r.actor,
      at: r.created_at,
      link: "/system/audit?inspect=" + encodeURIComponent(r.id),
    });
  if (tx.credited_at)
    steps.push({ label: zh ? "PayHex 已入账" : "Credited by PayHex", at: tx.credited_at, tone: "ok" });
  if (tx.swept_at) steps.push({ label: zh ? "已归集" : "Swept", at: tx.swept_at, tone: "ok" });
  for (const n of notifications ?? []) {
    const status =
      n.status === "exhausted"
        ? zh
          ? "重试已耗尽"
          : "Retries exhausted"
        : n.status === "pending"
          ? zh
            ? "待送达"
            : "Awaiting delivery"
          : formatStatus(n.status);
    steps.push({
      label: (zh ? "商户通知" : "Webhook") + " · " + status,
      at: n.updated_at,
      detail: [
        events[n.event_type] ?? n.event_type,
        n.order_level && (zh ? "整笔订单" : "Order-wide"),
        n.attempts > 0 && n.last_http_status && "HTTP " + n.last_http_status,
      ]
        .filter(Boolean)
        .join(" · "),
      tone: n.status === "delivered" ? "ok" : n.status === "exhausted" ? "danger" : "warn",
      link: "/webhooks?inspect=" + encodeURIComponent(n.id),
    });
  }
  steps.sort((a, b) => Date.parse(a.at) - Date.parse(b.at));
  // Keep a strict allowlist. Omit addresses, merchant metadata, actors, notes and payloads.
  const summary = [
    tx.id,
    tx.app_id,
    tx.owner_id,
    [
      tx.amount_usd,
      tx.token_symbol,
      tx.chain_code.toUpperCase(),
      shortHash(tx.tx_hash, 10, 6),
      "#" + tx.log_index,
    ].join(" · "),
    [tx.created_at, tx.status, tx.kyt_status, tx.manual_reason].filter(Boolean).join(" · "),
    ...(notifications ?? []).map((n) => [n.event_id, n.event_type, n.status, n.updated_at].join(" · ")),
  ].join("\n");
  return (
    <section className="activity">
      <header>
        <h3>{zh ? "交易进度" : "Activity"}</h3>
        <CopyButton
          key={tx.id}
          value={summary}
          label={zh ? "复制排查摘要" : "Copy summary"}
          copiedLabel={zh ? "已复制" : "Copied"}
        />
      </header>

      <ol>
        {steps.map((step, i) => {
          const body = (
            <>
              <span>
                {step.label}
                {step.link && <ChevronRight size={13} />}
              </span>
              <time dateTime={step.at}>{formatTimestamp(step.at, locale)}</time>
              {step.detail && <small>{step.detail}</small>}
            </>
          );
          return (
            <li key={i} data-tone={step.tone}>
              {step.link ? <Link to={step.link}>{body}</Link> : <div>{body}</div>}
            </li>
          );
        })}
      </ol>
      <p>
        {notifications?.length
          ? zh
            ? "送达仅表示商户接口已响应，业务到账请在商户端核对。"
            : "Delivery confirms an HTTP response. Check fulfillment with the merchant."
          : zh
            ? "暂无关联的商户通知。"
            : "No related merchant notifications."}
      </p>
      {tx.review_note && (
        <p className="mt-2">
          {tx.reviewed_by} · {tx.review_note}
        </p>
      )}
    </section>
  );
}
