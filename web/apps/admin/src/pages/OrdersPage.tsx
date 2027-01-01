import { useDebouncedFilter, useFilter, useInspection, Workbench, Inspector } from "../components/Workbench";
import { useAppScope } from "../lib/scope";
import { QueryFailure } from "../components/QueryFailure";
import React from "react";
import { Link } from "react-router";
import { useInfiniteQuery, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { ExternalLink, Receipt, Search } from "lucide-react";
import { Badge, Button, Card, CopyButton, EmptyState, Modal, MoneyAmount, useToast } from "@payhex/ui";
import { formatTimestamp, shortHash } from "@payhex/shared";
import { adminApi, extractErrorMessage, unwrap, type AdminOrderView } from "../lib/client";
import { useAdminI18n } from "../lib/i18n";
import { StatusBadge } from "../components/StatusBadge";

export function OrdersPage() {
  const { t, locale } = useAdminI18n();
  const toast = useToast();
  const qc = useQueryClient();

  const appId = useAppScope();
  const [status, setStatus] = useFilter("status");
  const [qInput, setQInput, q] = useDebouncedFilter("q");
  const view = useInspection();
  const [markingOrder, setMarkingOrder] = React.useState<AdminOrderView | null>(null);
  const [markNote, setMarkNote] = React.useState("");

  const appsQ = useQuery({
    queryKey: ["admin-apps"],
    queryFn: async () => unwrap(await adminApi.GET("/admin/v1/apps")).data ?? [],
  });
  const apps = appsQ.data ?? [];
  const appNameMap = React.useMemo(() => Object.fromEntries(apps.map((a) => [a.id, a.name])), [apps]);

  const ordersQ = useInfiniteQuery({
    queryKey: ["admin-orders", appId, status, q],
    initialPageParam: "",
    queryFn: async ({ pageParam }) =>
      unwrap(
        await adminApi.GET("/admin/v1/payment-orders", {
          params: {
            query: {
              app_id: appId || undefined,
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

  const items = ordersQ.data?.pages.flatMap((p) => p.data ?? []) ?? [];
  const inList = items.find((item) => item.id === view.id);
  // The bookmarked record may be outside the first page.
  const restored = useQuery({
    queryKey: ["admin-orders", appId, { record: view.id }],
    enabled: Boolean(view.id && !inList && ordersQ.isSuccess),
    queryFn: async () =>
      unwrap(
        await adminApi.GET("/admin/v1/payment-orders", {
          params: { query: { app_id: appId || undefined, q: view.id } },
        }),
      ).data?.find((row) => row.id === view.id) ?? null,
  });
  const selected = inList ?? restored.data;

  const markPaidMut = useMutation({
    mutationFn: async () => {
      if (!markingOrder) return;
      return unwrap(
        await adminApi.POST("/admin/v1/payment-orders/{id}/mark-paid", {
          params: { path: { id: markingOrder.id } },
          body: { note: markNote.trim() },
        }),
      );
    },
    onSuccess: (updated) => {
      toast.push(t.st_paid, "ok");
      setMarkingOrder(null);
      setMarkNote("");
      if (updated) view.select(updated.id);
      qc.invalidateQueries({ queryKey: ["admin-orders"] });
      qc.invalidateQueries({ queryKey: ["admin-overview"] });
    },
    onError: (e) => toast.push(extractErrorMessage(e), "danger"),
  });

  const failed = [ordersQ, appsQ].find((q) => q.isError);
  if (failed) return <QueryFailure query={failed} />;

  return (
    <div className="space-y-5">
      <div>
        <h1 className="text-xl font-semibold tracking-tight text-[var(--ph-ink)]">{t.ordersTitle}</h1>
        <p className="mt-0.5 text-[13px] text-[var(--ph-ink-muted)]">{t.ordersSub}</p>
      </div>

      <div className="flex flex-wrap items-center gap-2">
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
          value={status}
          onChange={(e) => setStatus(e.target.value)}
          className="h-8 rounded-lg border border-[var(--ph-border)] bg-white px-2.5 text-xs outline-none focus:border-[var(--ph-primary)]"
        >
          <option value="">
            {t.status}: {t.all}
          </option>
          <option value="open">{t.st_open}</option>
          <option value="paid">{t.st_paid}</option>
          <option value="closed">{t.st_closed}</option>
        </select>
      </div>

      <Workbench view={view} kind="orders">
        <Card className="overflow-hidden">
          {items.length === 0 && !ordersQ.isLoading ? (
            <EmptyState icon={<Receipt className="h-5 w-5" />} title={t.noData} />
          ) : (
            <div className="overflow-x-auto">
              <table className="w-full border-collapse text-left text-[13px]">
                <thead>
                  <tr className="border-b border-[var(--ph-border)] bg-[var(--ph-surface-muted)] text-[11px] font-medium uppercase tracking-wide text-[var(--ph-ink-muted)]">
                    <th className="px-4 py-2.5">{t.colTime}</th>
                    <th className="px-4 py-2.5">{t.colOrder}</th>
                    <th className="px-4 py-2.5">{t.colApp}</th>
                    <th className="px-4 py-2.5 text-right">{t.colPaidTotal}</th>
                    <th className="px-4 py-2.5">{t.colExpires}</th>
                    <th className="px-4 py-2.5">{t.status}</th>
                    <th className="px-4 py-2.5 text-right">{t.actions}</th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-[var(--ph-border)]">
                  {items.map((ord) => (
                    <tr
                      key={ord.id}
                      {...view.row(ord.id)}
                      className="cursor-pointer hover:bg-[var(--ph-surface-muted)]/70"
                    >
                      <td
                        data-field="date"
                        className="px-4 py-2.5 font-mono-num text-xs text-[var(--ph-ink-muted)] whitespace-nowrap"
                      >
                        {formatTimestamp(ord.created_at, locale)}
                      </td>
                      <td data-field="primary" className="px-4 py-2.5">
                        <div className="font-mono-num text-xs font-medium text-[var(--ph-ink)]">
                          {ord.external_order_id}
                        </div>
                        <div className="font-mono-num text-[11px] text-[var(--ph-ink-muted)]">
                          {shortHash(ord.id, 10, 6)}
                        </div>
                      </td>
                      <td data-field="sub" className="px-4 py-2.5 text-xs text-[var(--ph-ink-secondary)]">
                        {appNameMap[ord.app_id] ?? shortHash(ord.app_id)}
                      </td>
                      <td data-field="value" className="px-4 py-2.5 text-right whitespace-nowrap">
                        <MoneyAmount micro={ord.paid_micro_usd} className="text-xs font-medium" />
                        <span className="mx-1 text-[var(--ph-ink-faint)]">/</span>
                        <MoneyAmount micro={ord.amount_micro_usd} className="text-xs text-[var(--ph-ink-muted)]" />
                      </td>
                      <td
                        data-field="extra"
                        className="px-4 py-2.5 font-mono-num text-xs text-[var(--ph-ink-muted)] whitespace-nowrap"
                      >
                        {formatTimestamp(ord.expires_at, locale)}
                      </td>
                      <td data-field="status" className="px-4 py-2.5">
                        <StatusBadge status={ord.status} />
                      </td>
                      <td data-field="extra" className="px-4 py-2.5 text-right whitespace-nowrap">
                        {ord.status === "open" && ord.paid_micro_usd > 0 && (
                          <Button
                            variant="secondary"
                            size="xs"
                            onClick={() => {
                              setMarkingOrder(ord);
                              setMarkNote("");
                            }}
                          >
                            {t.forceMarkPaid}
                          </Button>
                        )}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
          {ordersQ.hasNextPage && (
            <div className="border-t border-[var(--ph-border)] px-4 py-2.5 text-center">
              <Button
                variant="ghost"
                size="sm"
                onClick={() => ordersQ.fetchNextPage()}
                disabled={ordersQ.isFetchingNextPage}
              >
                {t.loadMore}
              </Button>
            </div>
          )}
        </Card>
        <Inspector
          recordId={view.id}
          busy={ordersQ.isLoading || restored.isLoading}
          query={restored}
          open={Boolean(selected)}
          onOpenChange={(o) => !o && view.select("")}
          title={selected?.external_order_id ?? ""}
          subtitle={selected ? <span className="font-mono-num">{selected.id}</span> : undefined}
          footer={
            selected?.status === "open" && selected.paid_micro_usd > 0 ? (
              <Button
                size="sm"
                className="w-full"
                onClick={() => {
                  setMarkingOrder(selected);
                  setMarkNote("");
                }}
              >
                {t.forceMarkPaid}
              </Button>
            ) : undefined
          }
        >
          {selected && (
            <div className="space-y-4 text-xs">
              <Link className="block text-[var(--ph-primary)]" to={"/transfers?q=" + encodeURIComponent(selected.id)}>
                {t.navTransfers} →
              </Link>
              <div className="flex items-center justify-between rounded-xl border border-[var(--ph-border)] bg-[var(--ph-surface-muted)] p-3.5">
                <div>
                  <div className="text-[11px] text-[var(--ph-ink-muted)]">{t.colPaidTotal}</div>
                  <div className="mt-0.5 flex items-baseline gap-1.5">
                    <MoneyAmount micro={selected.paid_micro_usd} className="text-lg font-semibold" />
                    <span className="text-[var(--ph-ink-muted)]">/ ${selected.amount_usd}</span>
                  </div>
                </div>
                <StatusBadge status={selected.status} />
                {selected.closed_reason && (
                  <span className="text-xs text-[var(--ph-ink-muted)]">
                    {selected.closed_reason === "expired" ? t.closedExpired : t.closedCancelled}
                  </span>
                )}
              </div>

              <div className="space-y-2 rounded-xl border border-[var(--ph-border)] p-3.5">
                {selected.checkout_url && (
                  <div className="flex items-center justify-between gap-2">
                    <span className="text-[var(--ph-ink-muted)]">{t.checkoutUrlLabel}</span>
                    <div className="inline-flex items-center gap-1.5">
                      <CopyButton value={selected.checkout_url} label={t.copy} />
                      <a
                        href={selected.checkout_url}
                        target="_blank"
                        rel="noreferrer"
                        className="text-[var(--ph-primary)] hover:underline"
                      >
                        <ExternalLink className="h-3.5 w-3.5" />
                      </a>
                    </div>
                  </div>
                )}
                {selected.payer_email && (
                  <div className="flex justify-between gap-2">
                    <span className="text-[var(--ph-ink-muted)]">{t.payerEmailLabel}</span>
                    <span>{selected.payer_email}</span>
                  </div>
                )}
                {selected.payer_note && (
                  <div className="flex justify-between gap-2">
                    <span className="text-[var(--ph-ink-muted)]">{t.payerNoteLabel}</span>
                    <span>{selected.payer_note}</span>
                  </div>
                )}
                <div className="flex justify-between gap-2">
                  <span className="text-[var(--ph-ink-muted)]">{t.colExpires}</span>
                  <span className="font-mono-num">{formatTimestamp(selected.expires_at, locale)}</span>
                </div>
                {selected.paid_at && (
                  <div className="flex justify-between gap-2">
                    <span className="text-[var(--ph-ink-muted)]">{t.paidAtLabel}</span>
                    <span className="font-mono-num">{formatTimestamp(selected.paid_at, locale)}</span>
                  </div>
                )}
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
            </div>
          )}
        </Inspector>
      </Workbench>

      <Modal
        open={Boolean(markingOrder)}
        onOpenChange={(o) => !o && setMarkingOrder(null)}
        title={t.forceMarkPaidTitle}
        description={
          markingOrder
            ? markingOrder.external_order_id +
              " · " +
              markingOrder.paid_usd +
              " / " +
              markingOrder.amount_usd +
              " USD. " +
              t.forceMarkPaidDesc
            : t.forceMarkPaidDesc
        }
        size="sm"
      >
        <form
          onSubmit={(e) => {
            e.preventDefault();
            markPaidMut.mutate();
          }}
          className="space-y-3.5 text-xs"
        >
          <div>
            <label className="mb-1 block font-medium text-[var(--ph-ink-secondary)]">{t.note}</label>
            <input
              value={markNote}
              onChange={(e) => setMarkNote(e.target.value)}
              required
              placeholder={
                locale === "en" ? "e.g. Accepted $0.50 exchange fee shortfall" : "例如，同意扣除 0.50 美元的提币手续费"
              }
              className="w-full rounded-lg border border-[var(--ph-border)] px-3 py-2 outline-none focus:border-[var(--ph-primary)]"
            />
          </div>
          <div className="flex justify-end gap-2">
            <Button type="button" variant="secondary" size="sm" onClick={() => setMarkingOrder(null)}>
              {t.cancel}
            </Button>
            <Button type="submit" size="sm" disabled={markPaidMut.isPending}>
              {t.confirm}
            </Button>
          </div>
        </form>
      </Modal>
    </div>
  );
}
