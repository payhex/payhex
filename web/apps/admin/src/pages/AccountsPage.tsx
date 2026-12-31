import { QueryFailure } from "../components/QueryFailure";
import React from "react";
import { useSearchParams } from "react-router";
import { useInfiniteQuery, useQuery } from "@tanstack/react-query";
import { Search, UserCheck } from "lucide-react";
import { AddressPill, Badge, Button, Card, Drawer, EmptyState, MoneyAmount } from "@payhex/ui";
import { formatTimestamp } from "@payhex/shared";
import { adminApi, unwrap, type AdminDepositAccountView } from "../lib/client";
import { useAdminI18n } from "../lib/i18n";

export function AccountsPage() {
  const { t, locale } = useAdminI18n();
  const [searchParams] = useSearchParams();

  const [appId, setAppId] = React.useState("");
  const [q, setQ] = React.useState(() => searchParams.get("q") ?? "");
  const [selected, setSelected] = React.useState<AdminDepositAccountView | null>(null);

  React.useEffect(() => {
    const paramQ = searchParams.get("q");
    if (paramQ !== null) setQ(paramQ);
  }, [searchParams]);

  const appsQ = useQuery({
    queryKey: ["admin-apps"],
    queryFn: async () => unwrap(await adminApi.GET("/admin/v1/apps")).data ?? [],
  });
  const apps = appsQ.data ?? [];

  const accountsQ = useInfiniteQuery({
    queryKey: ["admin-accounts", appId, q],
    initialPageParam: "",
    queryFn: async ({ pageParam }) =>
      unwrap(
        await adminApi.GET("/admin/v1/deposit-accounts", {
          params: {
            query: {
              app_id: appId || undefined,
              q: q.trim() || undefined,
              cursor: pageParam || undefined,
              limit: 40,
            },
          },
        }),
      ),
    getNextPageParam: (lastPage) => (lastPage.has_more ? lastPage.next_cursor || undefined : undefined),
  });

  const receiversQ = useQuery({
    queryKey: ["admin-account-receivers", selected?.id],
    enabled: Boolean(selected),
    queryFn: async () =>
      unwrap(
        await adminApi.GET("/admin/v1/deposit-accounts/{id}/receivers", {
          params: { path: { id: selected!.id } },
        }),
      ).data ?? [],
  });

  const items = accountsQ.data?.pages.flatMap((p) => p.data ?? []) ?? [];

  const failed = [accountsQ, appsQ].find(q => q.isError);
  if (failed) return <QueryFailure query={failed} />;

  return (
    <div className="space-y-5">
      <div>
        <h1 className="text-xl font-semibold tracking-tight text-[var(--ph-ink)]">{t.accountsTitle}</h1>
        <p className="mt-0.5 text-[13px] text-[var(--ph-ink-muted)]">{t.accountsSub}</p>
      </div>

      <div className="flex flex-wrap items-center gap-2">
        <div className="relative min-w-[210px] max-w-xs flex-1">
          <Search className="pointer-events-none absolute left-2.5 top-2.5 h-3.5 w-3.5 text-[var(--ph-ink-faint)]" />
          <input
            value={q}
            onChange={(e) => setQ(e.target.value)}
            placeholder={t.searchPlaceholder}
            className="h-8 w-full rounded-lg border border-[var(--ph-border)] bg-white pl-8 pr-3 text-xs outline-none focus:border-[var(--ph-primary)]"
          />
        </div>
        <select
          value={appId}
          onChange={(e) => setAppId(e.target.value)}
          className="h-8 rounded-lg border border-[var(--ph-border)] bg-white px-2.5 text-xs outline-none focus:border-[var(--ph-primary)]"
        >
          <option value="">
            {t.colApp}: {t.all}
          </option>
          {apps.map((a) => (
            <option key={a.id} value={a.id}>
              {a.name}
            </option>
          ))}
        </select>
      </div>

      <Card className="overflow-hidden">
        {items.length === 0 && !accountsQ.isLoading ? (
          <EmptyState icon={<UserCheck className="h-5 w-5" />} title={t.noData} />
        ) : (
          <div className="overflow-x-auto">
            <table className="w-full border-collapse text-left text-[13px]">
              <thead>
                <tr className="border-b border-[var(--ph-border)] bg-[var(--ph-surface-muted)] text-[11px] font-medium uppercase tracking-wide text-[var(--ph-ink-muted)]">
                  <th className="px-4 py-2.5">{t.colUser}</th>
                  <th className="px-4 py-2.5">{t.colApp}</th>
                  <th className="px-4 py-2.5">{t.colActiveAddr}</th>
                  <th className="px-4 py-2.5 text-right">{t.colCreditedTotal}</th>
                  <th className="px-4 py-2.5 text-right">{t.colQuarantinedHist}</th>
                  <th className="px-4 py-2.5">{t.created}</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-[var(--ph-border)]">
                {items.map((acc) => (
                  <tr
                    key={acc.id}
                    onClick={() => setSelected(acc)}
                    className="cursor-pointer hover:bg-[var(--ph-surface-muted)]/70"
                  >
                    <td className="px-4 py-2.5">
                      <div className="font-medium text-[var(--ph-ink)]">{acc.external_user_id}</div>
                      <div className="font-mono-num text-[11px] text-[var(--ph-ink-muted)]">{acc.id}</div>
                    </td>
                    <td className="px-4 py-2.5 text-xs text-[var(--ph-ink-secondary)]">{acc.app_name}</td>
                    <td className="px-4 py-2.5" onClick={(e) => e.stopPropagation()}>
                      {acc.active_address ? <AddressPill value={acc.active_address} /> : "—"}
                    </td>
                    <td className="px-4 py-2.5 text-right">
                      <MoneyAmount micro={acc.credited_micro_usd} className="text-[13px] font-medium" />
                    </td>
                    <td className="px-4 py-2.5 text-right">
                      {acc.quarantined_count > 0 ? (
                        <Badge tone="danger" className="font-mono-num">
                          {acc.quarantined_count}
                        </Badge>
                      ) : (
                        <span className="font-mono-num text-xs text-[var(--ph-ink-faint)]">0</span>
                      )}
                    </td>
                    <td className="px-4 py-2.5 font-mono-num text-xs text-[var(--ph-ink-muted)] whitespace-nowrap">
                      {formatTimestamp(acc.created_at, locale)}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
        {accountsQ.hasNextPage && (
          <div className="border-t border-[var(--ph-border)] px-4 py-2.5 text-center">
            <Button
              variant="ghost"
              size="sm"
              onClick={() => accountsQ.fetchNextPage()}
              disabled={accountsQ.isFetchingNextPage}
            >
              {t.loadMore}
            </Button>
          </div>
        )}
      </Card>

      <Drawer
        open={Boolean(selected)}
        onOpenChange={(o) => !o && setSelected(null)}
        title={selected?.external_user_id ?? ""}
        subtitle={selected ? <span className="font-mono-num">{selected.id}</span> : undefined}
      >
        {selected && (
          <div className="space-y-4 text-xs">
            <div className="flex items-center justify-between rounded-xl border border-[var(--ph-border)] bg-[var(--ph-surface-muted)] p-3.5">
              <div>
                <div className="text-[11px] text-[var(--ph-ink-muted)]">{t.colCreditedTotal}</div>
                <MoneyAmount micro={selected.credited_micro_usd} className="mt-0.5 text-xl font-semibold" />
              </div>
              <Badge tone="ok">{selected.app_name}</Badge>
            </div>

            {selected.metadata && Object.keys(selected.metadata).length > 0 && (
              <div>
                <div className="mb-1.5 text-[11px] font-semibold uppercase tracking-wide text-[var(--ph-ink-muted)]">
                  {t.metadata}
                </div>
                <div className="flex flex-wrap gap-1.5 rounded-xl border border-[var(--ph-border)] p-3">
                  {Object.entries(selected.metadata).map(([k, v]) => (
                    <Badge key={k} tone="neutral" className="font-mono-num">
                      {k}={v}
                    </Badge>
                  ))}
                </div>
              </div>
            )}

            <div>
              <div className="mb-2 text-[11px] font-semibold uppercase tracking-wide text-[var(--ph-ink-muted)]">
                {t.receiverHistory}
              </div>
              <div className="space-y-2">
                {receiversQ.isError && <QueryFailure query={receiversQ} />}
                {(receiversQ.data ?? []).map((r) => (
                  <div
                    key={r.id}
                    className="flex items-center justify-between gap-2 rounded-lg border border-[var(--ph-border)] p-3"
                  >
                    <div className="min-w-0">
                      <AddressPill value={r.address} head={10} tail={8} />
                      {r.quarantine_reason && (
                        <div className="mt-1 text-[11px] text-[var(--ph-danger-ink)]">{r.quarantine_reason}</div>
                      )}
                    </div>
                    {r.quarantined_at ? (
                      <Badge tone="danger" dot>
                        {t.quarantinedBadge}
                      </Badge>
                    ) : r.retired_at ? (
                      <Badge tone="neutral">{t.retired}</Badge>
                    ) : (
                      <Badge tone="ok" dot>
                        {t.activeBadge}
                      </Badge>
                    )}
                  </div>
                ))}
              </div>
            </div>
          </div>
        )}
      </Drawer>
    </div>
  );
}
