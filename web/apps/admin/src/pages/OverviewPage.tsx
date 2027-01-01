import { useQuery } from "@tanstack/react-query";
import { waitTime } from "../components/Activity";
import { StatusBadge } from "../components/StatusBadge";
import { useAppScope } from "../lib/scope";
import { adminApi, unwrap } from "../lib/client";
import { QueryFailure } from "../components/QueryFailure";
import { Link } from "react-router";
import {
  AlertTriangle,
  ArrowRight,
  RefreshCw,
  ShieldAlert,
  Wallet,
  ChevronRight,
  Webhook,
  Landmark,
} from "lucide-react";
import { Badge, Button, Card, ChainIcon, MoneyAmount } from "@payhex/ui";
import { formatTimestamp } from "@payhex/shared";
import type { OverviewView } from "../lib/client";
import { useAdminI18n } from "../lib/i18n";

export function OverviewPage({
  data,
  refreshing,
  refresh,
}: {
  data?: OverviewView;
  refreshing: boolean;
  refresh: () => void;
}) {
  const { t, locale } = useAdminI18n();
  const chains = data?.chains ?? [];

  const zh = locale === "zh-CN";
  const appId = useAppScope();
  const recent = useQuery({
    queryKey: ["admin-transfers", appId, "recent"],
    queryFn: async () =>
      unwrap(
        await adminApi.GET("/admin/v1/transfers", {
          params: { query: { app_id: appId || undefined, limit: 5 } },
        }),
      ),
    refetchInterval: 15000,
  });
  const apps = useQuery({
    queryKey: ["admin-apps"],
    queryFn: async () => unwrap(await adminApi.GET("/admin/v1/apps")).data ?? [],
  });
  const tasks = [
    {
      count: data?.pending_reviews,
      icon: ShieldAlert,
      to: "/compliance/reviews",
      title: zh ? "入账待审核" : "Transfers to review",
      detail: data?.oldest_review_at
        ? (zh ? "最长等待 " : "Oldest wait ") + waitTime(data.oldest_review_at, locale)
        : "",
    },
    {
      count: data?.attention_sweeps,
      icon: Landmark,
      to: "/treasury/history?status=needs_attention",
      title: zh ? "归集需要核对" : "Sweeps to verify",
      detail: zh ? "已等待至少 5 分钟" : "Pending for at least 5 minutes",
    },
    {
      count: data?.exhausted_webhooks,
      icon: Webhook,
      to: "/webhooks?status=exhausted",
      title: zh ? "商户通知未送达" : "Undelivered webhooks",
      detail: zh ? "重试已耗尽" : "Retries exhausted",
    },
  ].filter((item) => item.count);

  return (
    <div className="space-y-6">
      {/* Header */}
      <div className="overview-heading flex flex-wrap items-center justify-between gap-3">
        <div>
          <h1 className="text-xl font-semibold tracking-tight text-[var(--ph-ink)]">{t.overviewTitle}</h1>
          <p className="mt-0.5 text-[13px] text-[var(--ph-ink-muted)]">{t.overviewSub}</p>
        </div>
        <div className="flex items-center gap-2">
          {data?.public_origin && (
            <span className="hidden rounded-lg border border-[var(--ph-border)] bg-[var(--ph-surface-muted)] px-2.5 py-1 font-mono-num text-[11px] text-[var(--ph-ink-secondary)] sm:inline-block">
              {data.public_origin}
            </span>
          )}
          <Button
            variant="secondary"
            size="sm"
            onClick={() => {
              refresh();
              recent.refetch();
            }}
            disabled={refreshing}
          >
            <RefreshCw className={`h-3.5 w-3.5 ${refreshing ? "animate-spin" : ""}`} />
            <span>{t.refresh}</span>
          </Button>
        </div>
      </div>

      {/* Maintenance Freeze Banner */}
      {data?.maintenance_freeze && (
        <div className="flex items-center justify-between gap-4 rounded-xl border border-[#fecdca] bg-[var(--ph-danger-bg)] px-4 py-3">
          <div className="flex items-center gap-2.5 text-[var(--ph-danger-ink)]">
            <AlertTriangle className="h-4 w-4 shrink-0" />
            <div>
              <div className="text-[13px] font-semibold">{t.bannerFreezeTitle}</div>
              <div className="text-xs opacity-90">{t.bannerFreezeSub}</div>
            </div>
          </div>
          <Link to="/system">
            <Button variant="danger" size="xs">
              {t.navSystem}
              <ArrowRight className="h-3 w-3" />
            </Button>
          </Link>
        </div>
      )}

      {tasks.length > 0 && (
        <section className="task-list">
          <h2>{zh ? "需要你处理" : "Needs attention"}</h2>
          <Card className="overflow-hidden">
            {tasks.map(({ count, icon: Icon, title, detail, to }) => (
              <Link to={to} key={to}>
                <Icon size={18} />
                <span>{title}</span>
                <small>{detail}</small>
                <strong>{count}</strong>
                <ChevronRight size={16} />
              </Link>
            ))}
          </Card>
        </section>
      )}
      <div className="balance-strip">
        <Card className="p-4">
          <div className="text-xs font-medium text-[var(--ph-ink-muted)]">{t.kpiTodayCredited}</div>
          <div className="mt-2">
            <MoneyAmount
              micro={data?.today_credited_micro_usd ?? 0}
              className="text-2xl font-semibold tracking-tight text-[var(--ph-ink)]"
            />
          </div>
          <div className="mt-2 text-xs text-[var(--ph-ink-muted)]">
            <span className="font-mono-num font-medium text-[var(--ph-ink-secondary)]">
              {data?.today_credited_count ?? 0}
            </span>{" "}
            {t.kpiTodayCount}
          </div>
        </Card>

        <Link to="/treasury" className="group block">
          <Card className="h-full p-4 transition-colors group-hover:border-[var(--ph-border-strong)]">
            <div className="flex items-center justify-between">
              <span className="text-xs font-medium text-[var(--ph-ink-muted)]">{t.kpiCleanPool}</span>
              <Wallet className="h-3.5 w-3.5 text-[var(--ph-ink-faint)] group-hover:text-[var(--ph-ink)]" />
            </div>
            <div className="mt-2">
              <MoneyAmount
                micro={data?.unswept_clean_micro_usd ?? 0}
                className="text-2xl font-semibold tracking-tight text-[var(--ph-ink)]"
              />
            </div>
            <div className="mt-2 flex items-center justify-between text-xs text-[var(--ph-ink-muted)]">
              <span>{t.kpiCleanPoolSub}</span>
              <ArrowRight className="h-3 w-3 opacity-0 transition-opacity group-hover:opacity-100" />
            </div>
          </Card>
        </Link>

        <Link to="/compliance/quarantine" className="group block">
          <Card className="h-full p-4 transition-colors group-hover:border-[var(--ph-border-strong)]">
            <div className="text-xs font-medium text-[var(--ph-ink-muted)]">{t.kpiQuarantined}</div>
            <div className="mt-2">
              <MoneyAmount
                micro={data?.quarantined_unswept_micro_usd ?? 0}
                className="text-2xl font-semibold tracking-tight text-[var(--ph-ink)]"
              />
            </div>
            <div className="mt-2 text-xs text-[var(--ph-ink-muted)]">
              <span className="font-mono-num font-medium text-[var(--ph-ink-secondary)]">
                {data?.quarantined_addresses ?? 0}
              </span>{" "}
              {t.kpiQuarantinedSub}
            </div>
          </Card>
        </Link>
      </div>

      {recent.isError ? (
        <QueryFailure query={recent} />
      ) : (
        Boolean(recent.data?.data?.length) && (
          <section className="recent">
            <header>
              <h2>{zh ? "最近入账" : "Recent transfers"}</h2>
              <Link to="/transfers">
                {zh ? "查看全部" : "View all"} <ChevronRight size={14} />
              </Link>
            </header>
            <Card className="overflow-hidden">
              {recent.data?.data?.map((tx) => (
                <Link key={tx.id} to={"/transfers?inspect=" + encodeURIComponent(tx.id)}>
                  <ChainIcon chain={tx.chain_code} className="size-6" />
                  <div className="min-w-0">
                    <div className="truncate font-medium">
                      {apps.data?.find((app) => app.id === tx.app_id)?.name || tx.app_id}
                    </div>
                    <small>
                      {tx.token_symbol} · {tx.chain_code.toUpperCase()}
                    </small>
                  </div>
                  <time>{formatTimestamp(tx.created_at, locale)}</time>
                  <StatusBadge status={tx.status} />
                  <MoneyAmount micro={tx.amount_micro_usd} className="font-medium" />
                </Link>
              ))}
            </Card>
          </section>
        )
      )}
      {/* Chain Health Table */}
      <Card className="overflow-hidden">
        <div className="flex items-center justify-between border-b border-[var(--ph-border)] px-5 py-3.5">
          <div>
            <h2 className="text-sm font-semibold text-[var(--ph-ink)]">{t.chainHealthTitle}</h2>
            <p className="mt-0.5 text-xs text-[var(--ph-ink-muted)]">{t.chainHealthSub}</p>
          </div>
          <Link to="/system" className="text-xs font-medium text-[var(--ph-primary)] hover:underline">
            {t.navSystem} →
          </Link>
        </div>
        <div className="overflow-x-auto">
          <table className="grouped-table w-full border-collapse text-left text-[13px]">
            <thead>
              <tr className="border-b border-[var(--ph-border)] bg-[var(--ph-surface-muted)] text-[11px] font-medium uppercase tracking-wide text-[var(--ph-ink-muted)]">
                <th className="px-5 py-2.5">{t.colChain}</th>
                <th className="px-4 py-2.5">{t.colStatus}</th>
                <th className="px-4 py-2.5">{t.colQuorum}</th>
                <th className="px-4 py-2.5 text-right">{t.colBlock}</th>
                <th className="px-5 py-2.5 text-right">{t.colGas}</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-[var(--ph-border)]">
              {chains.map((ch) => (
                <tr key={ch.code} className="hover:bg-[var(--ph-surface-muted)]/60">
                  <td data-label={t.colChain} className="px-5 py-3">
                    <div className="flex items-center gap-2.5">
                      <ChainIcon chain={ch.code} className="h-6 w-6" />
                      <div>
                        <div className="font-medium text-[var(--ph-ink)]">{ch.display_name}</div>
                        <div className="text-[11px] text-[var(--ph-ink-muted)]">{ch.network_standard}</div>
                      </div>
                    </div>
                  </td>
                  <td data-label={t.colStatus} className="px-4 py-3">
                    {!ch.enabled ? (
                      <Badge tone="neutral" dot>
                        {t.paused}
                      </Badge>
                    ) : ch.last_scan_error ? (
                      <div className="space-y-1">
                        <Badge tone="danger" dot title={ch.last_scan_error}>
                          {ch.last_scan_error.startsWith("RPC_DISAGREEMENT") ||
                          ch.last_scan_error.startsWith("CHAIN_REORG")
                            ? t.halted
                            : t.scanError}
                        </Badge>
                        <p className="max-w-xs break-words text-[11px] leading-snug text-[var(--ph-danger-ink)]">
                          {ch.last_scan_error}
                        </p>
                      </div>
                    ) : ch.payable ? (
                      <Badge tone="ok" dot>
                        {t.payable}
                      </Badge>
                    ) : (
                      <Badge tone="warn" dot>
                        {t.unready}
                      </Badge>
                    )}
                  </td>
                  <td data-label={t.colQuorum} className="px-4 py-3">
                    {ch.quorum_active ? (
                      <Badge tone="ok" dot>
                        {t.quorumOn} ({ch.rpc_configured})
                      </Badge>
                    ) : ch.rpc_configured === 1 ? (
                      <Badge tone="warn" dot>
                        {t.quorumSingle}
                      </Badge>
                    ) : (
                      <Badge tone="neutral">{t.quorumNone}</Badge>
                    )}
                  </td>
                  <td
                    data-label={t.colBlock}
                    className="px-4 py-3 text-right font-mono-num text-xs text-[var(--ph-ink-secondary)]"
                  >
                    {ch.last_scanned_block > 0 ? `#${ch.last_scanned_block.toLocaleString("en-US")}` : "—"}
                  </td>
                  <td data-label={t.colGas} className="px-5 py-3 text-right">
                    {ch.executor_balance_native ? (
                      <div className="inline-flex items-center gap-1.5">
                        <span className="font-mono-num text-xs text-[var(--ph-ink)]">
                          {ch.executor_balance_native} {ch.native_symbol}
                          {ch.gas_checked_at && (
                            <span className="block text-[10px] text-[var(--ph-ink-muted)]">
                              {formatTimestamp(ch.gas_checked_at, locale)}
                            </span>
                          )}
                        </span>
                        {ch.executor_gas_low && <Badge tone="danger">{t.gasLow}</Badge>}
                      </div>
                    ) : (
                      <span className="text-xs text-[var(--ph-ink-faint)]">—</span>
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </Card>
    </div>
  );
}
