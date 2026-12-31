import { Link } from "react-router";
import { AlertTriangle, ArrowRight, RefreshCw, ShieldAlert, Wallet } from "lucide-react";
import { Badge, Button, Card, ChainIcon, MoneyAmount } from "@payhex/ui";
import { formatTimestamp } from "@payhex/shared";
import type { OverviewView } from "../lib/client";
import { useAdminI18n } from "../lib/i18n";

export function OverviewPage({ data, refreshing, refresh }: { data?: OverviewView; refreshing: boolean; refresh: () => void }) {
  const { t, locale } = useAdminI18n();
  const chains = data?.chains ?? [];

  const alerts: Array<{ label: string; count: number; to: string; tone: "warn" | "danger" }> = [];
  if ((data?.pending_reviews ?? 0) > 0) {
    alerts.push({
      label: t.kpiPendingReviews,
      count: data!.pending_reviews,
      to: "/compliance/reviews",
      tone: "warn",
    });
  }
  if ((data?.attention_sweeps ?? 0) > 0) {
    alerts.push({
      label: t.st_needs_attention,
      count: data!.attention_sweeps,
      to: "/treasury/history?status=pending",
      tone: "danger",
    });
  }
  if ((data?.exhausted_webhooks ?? 0) > 0) {
    alerts.push({
      label: `${t.navWebhooks} (${t.st_exhausted})`,
      count: data!.exhausted_webhooks,
      to: "/webhooks?status=exhausted",
      tone: "danger",
    });
  }

  return (
    <div className="space-y-6">
      {/* Header */}
      <div className="flex flex-wrap items-center justify-between gap-3">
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
          <Button variant="secondary" size="sm" onClick={refresh} disabled={refreshing}>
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

      {/* Actionable Attention Strip */}
      {alerts.length > 0 && (
        <div className="flex flex-wrap items-center justify-between gap-3 rounded-xl border border-[#fedf89] bg-[var(--ph-warn-bg)] px-4 py-3">
          <div className="flex flex-wrap items-center gap-2">
            <ShieldAlert className="h-4 w-4 shrink-0 text-[var(--ph-warn-ink)]" />
            <span className="text-[13px] font-semibold text-[var(--ph-warn-ink)]">{t.bannerActionRequired}:</span>
            {alerts.map((a) => (
              <Link key={a.to + a.label} to={a.to}>
                <Badge tone={a.tone} dot className="hover:opacity-85">
                  {a.label}: <span className="font-mono-num font-semibold">{a.count}</span>
                </Badge>
              </Link>
            ))}
          </div>
        </div>
      )}

      {/* 4 Primary KPIs */}
      <div className="grid grid-cols-1 gap-4 sm:grid-cols-2 lg:grid-cols-4">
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

        <Link to="/compliance/reviews" className="group block">
          <Card className="h-full p-4 transition-colors group-hover:border-[var(--ph-border-strong)]">
            <div className="flex items-center justify-between">
              <span className="text-xs font-medium text-[var(--ph-ink-muted)]">{t.kpiPendingReviews}</span>
              {(data?.pending_reviews ?? 0) > 0 && <Badge tone="warn" dot>{t.st_manual_review}</Badge>}
            </div>
            <div className="mt-2 font-mono-num text-2xl font-semibold tracking-tight text-[var(--ph-ink)]">
              {data?.pending_reviews ?? 0}
            </div>
            <div className="mt-2 flex items-center justify-between text-xs text-[var(--ph-ink-muted)]">
              <span>{t.kpiPendingReviewsSub}</span>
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
          <table className="w-full border-collapse text-left text-[13px]">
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
                  <td className="px-5 py-3">
                    <div className="flex items-center gap-2.5">
                      <ChainIcon chain={ch.code} className="h-6 w-6" />
                      <div>
                        <div className="font-medium text-[var(--ph-ink)]">{ch.display_name}</div>
                        <div className="text-[11px] text-[var(--ph-ink-muted)]">{ch.network_standard}</div>
                      </div>
                    </div>
                  </td>
                  <td className="px-4 py-3">
                    {!ch.enabled ? (
                      <Badge tone="neutral" dot>{t.paused}</Badge>
                    ) : ch.last_scan_error ? (
                      <div className="space-y-1">
                        <Badge tone="danger" dot title={ch.last_scan_error}>
                          {ch.last_scan_error.startsWith("RPC_DISAGREEMENT") || ch.last_scan_error.startsWith("CHAIN_REORG")
                            ? t.halted
                            : t.scanError}
                        </Badge>
                        <p className="max-w-xs break-words text-[11px] leading-snug text-[var(--ph-danger-ink)]">
                          {ch.last_scan_error}
                        </p>
                      </div>
                    ) : ch.payable ? (
                      <Badge tone="ok" dot>{t.payable}</Badge>
                    ) : (
                      <Badge tone="warn" dot>{t.unready}</Badge>
                    )}
                  </td>
                  <td className="px-4 py-3">
                    {ch.quorum_active ? (
                      <Badge tone="ok" dot>
                        {t.quorumOn} ({ch.rpc_configured})
                      </Badge>
                    ) : ch.rpc_configured === 1 ? (
                      <Badge tone="warn" dot>{t.quorumSingle}</Badge>
                    ) : (
                      <Badge tone="neutral">{t.quorumNone}</Badge>
                    )}
                  </td>
                  <td className="px-4 py-3 text-right font-mono-num text-xs text-[var(--ph-ink-secondary)]">
                    {ch.last_scanned_block > 0 ? `#${ch.last_scanned_block.toLocaleString("en-US")}` : "—"}
                  </td>
                  <td className="px-5 py-3 text-right">
                    {ch.executor_balance_native ? (
                      <div className="inline-flex items-center gap-1.5">
                        <span className="font-mono-num text-xs text-[var(--ph-ink)]">
                          {ch.executor_balance_native} {ch.native_symbol}
                          {ch.gas_checked_at && <span className="block text-[10px] text-[var(--ph-ink-muted)]">{formatTimestamp(ch.gas_checked_at, locale)}</span>}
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
