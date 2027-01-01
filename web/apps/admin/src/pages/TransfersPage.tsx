import { useActivity, Activity } from "../components/Activity";
import { useDebouncedFilter, useFilter, useInspection, Workbench, Inspector } from "../components/Workbench";
import { useAppScope, scopeParams } from "../lib/scope";
import { QueryFailure } from "../components/QueryFailure";
import React from "react";
import { Link } from "react-router";
import { useInfiniteQuery, useQuery } from "@tanstack/react-query";
import { ArrowDownLeft, Clock, Download, Search } from "lucide-react";
import { AddressPill, Badge, Button, Card, ChainIcon, EmptyState, MoneyAmount, TokenIcon } from "@payhex/ui";
import { formatTimestamp, shortHash } from "@payhex/shared";
import { adminApi, explorerAddrUrl, explorerTxUrl, prettyJSON, unwrap, type TransferView } from "../lib/client";
import { useAdminI18n } from "../lib/i18n";
import { StatusBadge } from "../components/StatusBadge";

export function TransfersPage() {
  const { t, locale, formatReason } = useAdminI18n();
  const appId = useAppScope();
  const [chain, setChain] = useFilter("chain");
  const [status, setStatus] = useFilter("status");
  const [qInput, setQInput, q] = useDebouncedFilter("q");
  const view = useInspection();

  const appsQ = useQuery({
    queryKey: ["admin-apps"],
    queryFn: async () => unwrap(await adminApi.GET("/admin/v1/apps")).data ?? [],
  });
  const apps = appsQ.data ?? [];
  const appNameMap = React.useMemo(() => Object.fromEntries(apps.map((a) => [a.id, a.name])), [apps]);

  const pendingQ = useQuery({
    queryKey: ["admin-pending-transfers", appId],
    queryFn: async () => unwrap(await adminApi.GET("/admin/v1/transfers/pending", scopeParams(appId))).data ?? [],
    refetchInterval: 10_000,
  });

  const transfersQ = useInfiniteQuery({
    queryKey: ["admin-transfers", appId, chain, status, q],
    initialPageParam: "",
    queryFn: async ({ pageParam }) =>
      unwrap(
        await adminApi.GET("/admin/v1/transfers", {
          params: {
            query: {
              app_id: appId || undefined,
              chain: chain || undefined,
              status: status || undefined,
              q: q.trim() || undefined,
              cursor: pageParam || undefined,
              limit: 40,
            },
          },
        }),
      ),
    getNextPageParam: (lastPage) => (lastPage.has_more ? lastPage.next_cursor || undefined : undefined),
  });

  const items = transfersQ.data?.pages.flatMap((p) => p.data ?? []) ?? [];
  const activity = useActivity(view.id);
  const selected = activity.data?.transfer ?? items.find((item) => item.id === view.id);
  const pendingItems = pendingQ.data ?? [];

  const csvParams = new URLSearchParams();
  if (appId) csvParams.set("app_id", appId);
  if (chain) csvParams.set("chain", chain);
  if (status) csvParams.set("status", status);
  const csvHref = `/admin/v1/transfers/export.csv${csvParams.toString() ? `?${csvParams.toString()}` : ""}`;

  const failed = [transfersQ, pendingQ, appsQ].find((q) => q.isError);
  if (failed) return <QueryFailure query={failed} />;

  return (
    <div className="space-y-5">
      <div>
        <h1 className="text-xl font-semibold tracking-tight text-[var(--ph-ink)]">{t.transfersTitle}</h1>
        <p className="mt-0.5 text-[13px] text-[var(--ph-ink-muted)]">{t.transfersSub}</p>
      </div>

      {pendingItems.length > 0 && (
        <Card className="border-[#b2ddff] bg-[var(--ph-info-bg)]/50 p-4">
          <div className="mb-2 flex items-center gap-2 text-xs font-semibold text-[var(--ph-info-ink)]">
            <Clock className="h-3.5 w-3.5" />
            <span>
              {t.confirmingBannerTitle} ({pendingItems.length})
            </span>
          </div>
          <div className="grid grid-cols-1 gap-2 sm:grid-cols-2 lg:grid-cols-3">
            {pendingItems.slice(0, 6).map((p) => (
              <div
                key={p.id}
                className="flex items-center justify-between gap-2 rounded-lg border border-[#b2ddff] bg-white px-3 py-2 text-xs"
              >
                <div className="flex min-w-0 items-center gap-1.5">
                  <ChainIcon chain={p.chain_code} className="h-4 w-4 shrink-0" />
                  <span className="truncate font-mono-num">{shortHash(p.tx_hash, 8, 6)}</span>
                </div>
                <div className="flex shrink-0 items-center gap-2">
                  <MoneyAmount micro={p.amount_micro_usd} className="font-medium" />
                  <Badge tone="info" className="font-mono-num">
                    {p.confirmations}/{p.min_confirmations}
                  </Badge>
                </div>
              </div>
            ))}
          </div>
        </Card>
      )}

      {/* Filter Toolbar */}
      <div className="ledger-tools flex flex-wrap items-center gap-2">
        <div className="relative min-w-[210px] max-w-xs flex-1">
          <Search className="pointer-events-none absolute left-2.5 top-2.5 h-3.5 w-3.5 text-[var(--ph-ink-faint)]" />
          <input
            value={qInput}
            onChange={(e) => setQInput(e.target.value)}
            placeholder={t.searchPlaceholder}
            className="h-8 w-full rounded-lg border border-[var(--ph-border)] bg-white pl-8 pr-3 text-xs outline-none focus:border-[var(--ph-primary)]"
          />
        </div>
        <select
          value={chain}
          aria-label={t.colChain}
          onChange={(e) => setChain(e.target.value)}
          className="h-8 rounded-lg border border-[var(--ph-border)] bg-white px-2.5 text-xs text-[var(--ph-ink)] outline-none focus:border-[var(--ph-primary)]"
        >
          <option value="">
            {t.colChain}: {t.all}
          </option>
          <option value="bsc">BSC</option>
          <option value="arbitrum">Arbitrum</option>
          <option value="base">Base</option>
          <option value="polygon">Polygon</option>
        </select>
        <select
          value={status}
          aria-label={t.status}
          onChange={(e) => setStatus(e.target.value)}
          className="h-8 rounded-lg border border-[var(--ph-border)] bg-white px-2.5 text-xs text-[var(--ph-ink)] outline-none focus:border-[var(--ph-primary)]"
        >
          <option value="">
            {t.status}: {t.all}
          </option>
          <option value="credited">{t.st_credited}</option>
          <option value="treasury_only">{t.st_treasury_only}</option>
          <option value="below_minimum">{t.st_below_minimum}</option>
          <option value="manual_review">{t.st_manual_review}</option>
          <option value="rejected">{t.st_rejected}</option>
        </select>
        <div className="ml-auto">
          <a href={csvHref} download aria-label={t.exportCsv} title={t.exportCsv}>
            <Download className="h-3.5 w-3.5" />
            <span>{t.exportCsv}</span>
          </a>
        </div>
      </div>

      {/* Confirmed Transfers Table */}
      <Workbench view={view} kind="transfers">
        <Card className="overflow-hidden">
          {items.length === 0 && !transfersQ.isLoading ? (
            <EmptyState icon={<ArrowDownLeft className="h-5 w-5" />} title={t.noData} />
          ) : (
            <div className="overflow-x-auto">
              <table className="w-full border-collapse text-left text-[13px]">
                <thead>
                  <tr className="border-b border-[var(--ph-border)] bg-[var(--ph-surface-muted)] text-[11px] font-medium uppercase tracking-wide text-[var(--ph-ink-muted)]">
                    <th className="px-4 py-2.5">{t.colTime}</th>
                    <th className="px-4 py-2.5">{t.colAsset}</th>
                    <th className="px-4 py-2.5">{t.colTxHash}</th>
                    <th className="px-4 py-2.5">{t.colApp}</th>
                    <th className="px-4 py-2.5 text-right">{t.colAmount}</th>
                    <th className="px-4 py-2.5">{t.colKyt}</th>
                    <th className="px-4 py-2.5">{t.status}</th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-[var(--ph-border)]">
                  {items.map((tx) => (
                    <tr
                      key={tx.id}
                      {...view.row(tx.id)}
                      className="cursor-pointer hover:bg-[var(--ph-surface-muted)]/70"
                    >
                      <td
                        data-field="date"
                        className="px-4 py-2.5 font-mono-num text-xs text-[var(--ph-ink-muted)] whitespace-nowrap"
                      >
                        {formatTimestamp(tx.created_at, locale)}
                      </td>
                      <td data-field="sub" className="px-4 py-2.5 whitespace-nowrap">
                        <div className="inline-flex items-center gap-1.5">
                          <ChainIcon chain={tx.chain_code} className="h-4 w-4" />
                          <TokenIcon symbol={tx.token_symbol} className="h-3.5 w-3.5" />
                          <span className="text-xs font-medium text-[var(--ph-ink)]">{tx.token_symbol}</span>
                          <span className="text-xs text-[var(--ph-ink-muted)]">{tx.chain_code.toUpperCase()}</span>
                        </div>
                      </td>
                      <td data-field="extra" className="px-4 py-2.5">
                        <AddressPill value={tx.tx_hash} explorerUrl={explorerTxUrl(tx.chain_code, tx.tx_hash)} />
                      </td>
                      <td data-field="primary" className="px-4 py-2.5 text-xs text-[var(--ph-ink-secondary)]">
                        {appNameMap[tx.app_id] ?? shortHash(tx.app_id)}
                      </td>
                      <td data-field="value" className="px-4 py-2.5 text-right">
                        <MoneyAmount micro={tx.amount_micro_usd} className="text-[13px] font-medium" />
                      </td>
                      <td data-field="extra" className="px-4 py-2.5">
                        <StatusBadge status={tx.kyt_status} />
                      </td>
                      <td data-field="status" className="px-4 py-2.5">
                        <StatusBadge status={tx.status} />
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
          {transfersQ.hasNextPage && (
            <div className="border-t border-[var(--ph-border)] px-4 py-2.5 text-center">
              <Button
                variant="ghost"
                size="sm"
                onClick={() => transfersQ.fetchNextPage()}
                disabled={transfersQ.isFetchingNextPage}
              >
                {t.loadMore}
              </Button>
            </div>
          )}
        </Card>
        <Inspector
          recordId={view.id}
          busy={activity.isLoading}
          query={activity}
          open={Boolean(selected)}
          onOpenChange={(o) => !o && view.select("")}
          title={
            selected
              ? `${appNameMap[selected.app_id] ?? shortHash(selected.app_id)} · ${selected.token_symbol} · ${selected.chain_code.toUpperCase()}`
              : ""
          }
          subtitle={selected ? <span className="font-mono-num">{selected.id}</span> : undefined}
          footer={
            selected?.status === "manual_review" ? (
              <Link to={`/compliance/reviews?inspect=${encodeURIComponent(selected.id)}`}>
                <Button variant="primary" size="sm" className="w-full">
                  {t.openCompliance}
                </Button>
              </Link>
            ) : undefined
          }
        >
          {selected && (
            <div className="space-y-4 text-xs">
              <div className="flex items-center justify-between rounded-xl border border-[var(--ph-border)] bg-[var(--ph-surface-muted)] p-3.5">
                <div>
                  <div className="text-[11px] text-[var(--ph-ink-muted)]">{t.colAmount}</div>
                  <MoneyAmount
                    micro={selected.amount_micro_usd}
                    suffix={selected.token_symbol}
                    className="mt-0.5 text-xl font-semibold text-[var(--ph-ink)]"
                  />
                </div>
                <div className="flex flex-col items-end gap-1.5">
                  <StatusBadge status={selected.status} />
                  <StatusBadge status={selected.kyt_status} />
                </div>
              </div>

              <Activity query={activity} tx={selected} />
              <div className="space-y-2 rounded-xl border border-[var(--ph-border)] p-3.5">
                <div className="flex justify-between gap-2">
                  <span className="text-[var(--ph-ink-muted)]">{t.colTxHash}</span>
                  <AddressPill
                    value={selected.tx_hash}
                    explorerUrl={explorerTxUrl(selected.chain_code, selected.tx_hash)}
                  />
                </div>
                <div className="flex justify-between gap-2">
                  <span className="text-[var(--ph-ink-muted)]">{t.colFrom}</span>
                  <AddressPill
                    value={selected.from_address}
                    explorerUrl={explorerAddrUrl(selected.chain_code, selected.from_address)}
                  />
                </div>
                <div className="flex justify-between gap-2">
                  <span className="text-[var(--ph-ink-muted)]">{t.colTo}</span>
                  <AddressPill
                    value={selected.to_address}
                    explorerUrl={explorerAddrUrl(selected.chain_code, selected.to_address)}
                  />
                </div>
                <div className="flex justify-between gap-2">
                  <span className="text-[var(--ph-ink-muted)]">{t.owner}</span>
                  <Link
                    className="font-mono-num text-[var(--ph-primary)] hover:underline"
                    to={
                      (selected.owner_kind === "payment_order" ? "/orders?q=" : "/accounts?q=") +
                      encodeURIComponent(selected.owner_id) +
                      "&inspect=" +
                      encodeURIComponent(selected.owner_id)
                    }
                  >
                    {selected.owner_id}
                  </Link>
                </div>
                <div className="flex justify-between gap-2">
                  <span className="text-[var(--ph-ink-muted)]">{t.blockLogLabel}</span>
                  <span className="font-mono-num">
                    #{selected.block_number} · #{selected.log_index}
                  </span>
                </div>
                {selected.manual_reason && (
                  <div className="flex justify-between gap-2">
                    <span className="text-[var(--ph-ink-muted)]">{t.reason}</span>
                    <Badge tone="warn">{formatReason(selected.manual_reason)}</Badge>
                  </div>
                )}
                {selected.sweep_batch_id && (
                  <div className="flex justify-between gap-2">
                    <span className="text-[var(--ph-ink-muted)]">{t.navTreasury}</span>
                    <Link
                      to={`/treasury/history?status=${selected.swept_at ? "confirmed" : "pending"}&inspect=${encodeURIComponent(selected.sweep_batch_id)}`}
                      className="text-[var(--ph-primary)] hover:underline"
                    >
                      {selected.swept_at ? t.st_confirmed : t.st_pending}
                    </Link>
                  </div>
                )}
                {selected.swept_tx_hash && (
                  <div className="flex justify-between gap-2">
                    <span className="text-[var(--ph-ink-muted)]">{t.sweepTxLabel}</span>
                    <AddressPill
                      value={selected.swept_tx_hash}
                      explorerUrl={explorerTxUrl(selected.chain_code, selected.swept_tx_hash)}
                    />
                  </div>
                )}
              </div>

              <details>
                <summary className="cursor-pointer font-medium">{t.rawEvidence}</summary>
                <pre className="max-h-60 overflow-auto rounded-xl border border-[var(--ph-border)] bg-[var(--ph-surface-muted)] p-3 font-mono-num text-[11px]">
                  {prettyJSON(selected.kyt_detail_json)}
                </pre>
              </details>
            </div>
          )}
        </Inspector>
      </Workbench>
    </div>
  );
}
