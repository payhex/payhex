import { Workbench, Inspector, useDebouncedFilter, useFilter, useInspection } from "../components/Workbench";
import { Activity, useActivity, waitTime } from "../components/Activity";
import { useAppScope } from "../lib/scope";
import { QueryFailure } from "../components/QueryFailure";
import React from "react";
import { useNavigate, useParams } from "react-router";
import { useMutation, useInfiniteQuery, useQuery, useQueryClient } from "@tanstack/react-query";
import { CheckCircle2, RefreshCw, RotateCw, ShieldCheck } from "lucide-react";
import {
  AddressPill,
  Badge,
  Button,
  Card,
  ChainIcon,
  EmptyState,
  Modal,
  MoneyAmount,
  Switch,
  Tabs,
  TokenIcon,
  useToast,
} from "@payhex/ui";
import { formatTimestamp } from "@payhex/shared";
import {
  adminApi,
  explorerAddrUrl,
  explorerTxUrl,
  extractErrorMessage,
  prettyJSON,
  unwrap,
  usdToMicro,
  type QuarantinedReceiverView,
  type OverviewView,
  type TransferView,
} from "../lib/client";
import { useAdminI18n } from "../lib/i18n";
import { StatusBadge } from "../components/StatusBadge";

type ComplianceTab = "reviews" | "quarantine";

export function CompliancePage({ overview }: { overview?: OverviewView }) {
  const appId = useAppScope();
  const { tab = "reviews" } = useParams();
  const activeTab: ComplianceTab = tab === "quarantine" ? "quarantine" : "reviews";
  const navigate = useNavigate();
  const { t, locale, formatReason } = useAdminI18n();
  const zh = locale === "zh-CN";
  const [reason, setReason] = useFilter("reason");
  const [minInput, setMinInput, min] = useDebouncedFilter("min");
  const [maxInput, setMaxInput, max] = useDebouncedFilter("max");
  const lowInput = usdToMicro(minInput.trim() || "0");
  const highInput = usdToMicro(maxInput.trim() || "0");
  const low = usdToMicro(min.trim() || "0");
  const high = usdToMicro(max.trim() || "0");
  const invalidRange = (rawMax: string, lo: number, hi: number) =>
    !Number.isSafeInteger(lo) ||
    !Number.isSafeInteger(hi) ||
    lo < 0 ||
    hi < 0 ||
    (Boolean(rawMax.trim()) && (hi === 0 || lo > hi));
  const invalid = invalidRange(maxInput, lowInput, highInput);
  const queryInvalid = invalid || invalidRange(max, low, high);
  const reviewsQ = useInfiniteQuery({
    queryKey: ["admin-compliance-reviews", appId, reason, low, high],
    refetchInterval: 30000,
    enabled: activeTab === "reviews" && !queryInvalid,
    initialPageParam: "",
    queryFn: async ({ pageParam }) =>
      unwrap(
        await adminApi.GET("/admin/v1/transfers/reviews", {
          params: {
            query: {
              app_id: appId || undefined,
              reason: reason || undefined,
              min_micro_usd: low,
              max_micro_usd: high,
              limit: 30,
              cursor: pageParam || undefined,
            },
          },
        }),
      ),
    getNextPageParam: (page) => page.next_cursor || undefined,
  });
  const quarantinedQ = useInfiniteQuery({
    queryKey: ["admin-compliance-quarantined", appId],
    enabled: activeTab === "quarantine",
    initialPageParam: "",
    queryFn: async ({ pageParam }) =>
      unwrap(
        await adminApi.GET("/admin/v1/receivers/quarantined", {
          params: { query: { app_id: appId || undefined, limit: 30, cursor: pageParam || undefined } },
        }),
      ),
    getNextPageParam: (page) => page.next_cursor || undefined,
  });
  const activeQuery = activeTab === "reviews" ? reviewsQ : quarantinedQ;
  const reviewItems = reviewsQ.data?.pages.flatMap((page) => page.data ?? []) ?? [];
  const quarantinedItems = quarantinedQ.data?.pages.flatMap((page) => page.data ?? []) ?? [];

  return (
    <div className="space-y-5">
      <div>
        <h1 className="text-xl font-semibold tracking-tight text-[var(--ph-ink)]">{t.complianceTitle}</h1>
        <p className="mt-0.5 text-[13px] text-[var(--ph-ink-muted)]">{t.complianceSub}</p>
      </div>

      <Tabs<ComplianceTab>
        value={activeTab}
        onChange={(next) => navigate(`/compliance/${next}`)}
        items={[
          { value: "reviews", label: t.tabReviewQueue, count: overview?.pending_reviews },
          {
            value: "quarantine",
            label: t.tabQuarantined,
            count: quarantinedQ.data?.pages[0]?.total ?? overview?.quarantined_addresses,
          },
        ]}
      />

      {activeTab === "reviews" && (
        <div className="review-filters">
          <select aria-label={t.reason} value={reason} onChange={(e) => setReason(e.target.value)}>
            <option value="">{zh ? "全部原因" : "All reasons"}</option>
            {[
              "kyt_flagged",
              "kyt_error",
              "address_quarantined",
              "address_retired",
              "order_expired",
              "order_closed",
              "order_already_paid",
            ].map((item) => (
              <option value={item} key={item}>
                {formatReason(item)}
              </option>
            ))}
          </select>
          <div>
            <input
              aria-label={zh ? "最低金额" : "Minimum USD"}
              placeholder={zh ? "最低金额 $" : "Min USD"}
              inputMode="decimal"
              value={minInput}
              onChange={(e) => setMinInput(e.target.value)}
            />
            <span>–</span>
            <input
              aria-label={zh ? "最高金额" : "Maximum USD"}
              placeholder={zh ? "最高金额 $" : "Max USD"}
              inputMode="decimal"
              value={maxInput}
              onChange={(e) => setMaxInput(e.target.value)}
            />
          </div>
          <span>{zh ? "等待最久优先" : "Oldest first"}</span>
        </div>
      )}
      {activeTab === "reviews" && invalid ? (
        <p className="text-sm text-[var(--ph-danger-ink)]" role="alert">
          {zh
            ? "请检查金额范围，最高金额须大于零，最多支持六位小数。"
            : "Check the range. Maximum must be positive. Use up to six decimals."}
        </p>
      ) : activeQuery.isError ? (
        <QueryFailure query={activeQuery} />
      ) : activeTab === "reviews" ? (
        <ReviewQueueTab items={reviewItems} loading={reviewsQ.isLoading} filtered={!!(reason || min || max)} />
      ) : (
        <QuarantineTab items={quarantinedItems} loading={quarantinedQ.isLoading} />
      )}
      {activeQuery.hasNextPage && (
        <Button variant="secondary" disabled={activeQuery.isFetching} onClick={() => activeQuery.fetchNextPage()}>
          {t.loadMore}
        </Button>
      )}
    </div>
  );
}

function ReviewQueueTab({ items, loading, filtered }: { items: TransferView[]; loading: boolean; filtered: boolean }) {
  const { t, locale, formatReason, formatStatus } = useAdminI18n();
  const toast = useToast();
  const qc = useQueryClient();

  const view = useInspection();
  const activity = useActivity(view.id);
  const inspect = activity.data?.transfer ?? items.find((row) => row.id === view.id);
  const apps = useQuery({
    queryKey: ["admin-apps"],
    queryFn: async () => unwrap(await adminApi.GET("/admin/v1/apps")).data ?? [],
  });
  const appName = (id: string) => apps.data?.find((app) => app.id === id)?.name ?? id;
  function advance(ids: string[]) {
    if (!ids.includes(view.id)) return;
    const index = items.findIndex((item) => item.id === view.id);
    const remaining = (index < 0 ? items : [...items.slice(index + 1), ...items.slice(0, index)]).filter(
      (item) => !ids.includes(item.id),
    );
    view.select(remaining[0]?.id ?? "");
  }

  const [approving, setApproving] = React.useState<TransferView | null>(null);
  const [lateOrderId, setLateOrderId] = React.useState<string | null>(null);
  const [selectedIds, setSelectedIds] = React.useState<string[]>([]);
  const [rejecting, setRejecting] = React.useState<TransferView | null>(null);
  const [note, setNote] = React.useState("");
  const [quarantineAddr, setQuarantineAddr] = React.useState(true);

  const lateReviewQ = useQuery({
    queryKey: ["admin-late-review", lateOrderId],
    enabled: Boolean(lateOrderId),
    queryFn: async () =>
      unwrap(
        await adminApi.GET("/admin/v1/payment-orders/{id}/late-review", {
          params: { path: { id: lateOrderId! } },
        }),
      ),
  });
  const lateOrder = lateReviewQ.data?.order;
  const lateTransfers = lateReviewQ.data?.transfers ?? [];
  const selectedTotalMicro = lateTransfers.reduce(
    (sum, row) => sum + (selectedIds.includes(row.id) ? row.amount_micro_usd : 0),
    0,
  );
  const minFulfillMicro = lateOrder ? Math.max(lateOrder.amount_micro_usd - lateOrder.tolerance_micro_usd, 0) : 0;
  const meetsFulfillThreshold = lateOrder ? selectedTotalMicro >= minFulfillMicro : false;

  function invalidateAll() {
    qc.invalidateQueries({ queryKey: ["admin-activity"] });
    qc.invalidateQueries({ queryKey: ["admin-webhooks"] });
    qc.invalidateQueries({ queryKey: ["admin-compliance-reviews"] });
    qc.invalidateQueries({ queryKey: ["admin-compliance-quarantined"] });
    qc.invalidateQueries({ queryKey: ["admin-overview"] });
    qc.invalidateQueries({ queryKey: ["admin-transfers"] });
    qc.invalidateQueries({ queryKey: ["admin-orders"] });
    qc.invalidateQueries({ queryKey: ["admin-sweep-summary"] });
  }

  const recheckMut = useMutation({
    mutationFn: async (id: string) =>
      unwrap(
        await adminApi.POST("/admin/v1/transfers/{id}/recheck-kyt", {
          params: { path: { id } },
          body: { note: "Operator triggered KYT recheck" },
        }),
      ),
    onSuccess: (updated) => {
      if (updated.status !== "manual_review") advance([updated.id]);
      toast.push(
        `${t.recheckKyt}: ${updated.status} (${updated.kyt_status})`,
        updated.status === "credited" ? "ok" : "info",
      );
      invalidateAll();
    },
    onError: (e) => toast.push(extractErrorMessage(e), "danger"),
  });

  const approveMut = useMutation({
    mutationFn: async () => {
      if (!approving) return;
      return unwrap(
        await adminApi.POST("/admin/v1/transfers/{id}/approve", {
          params: { path: { id: approving.id } },
          body: { note: note.trim() },
        }),
      );
    },
    onSuccess: (updated) => {
      toast.push(t.st_credited, "ok");
      if (updated) advance([updated.id]);
      setApproving(null);
      setNote("");
      invalidateAll();
    },
    onError: (e) => toast.push(extractErrorMessage(e), "danger"),
  });

  const resolveMut = useMutation({
    mutationFn: async (action: "fulfill" | "recover") => {
      if (!lateOrderId) return;
      return unwrap(
        await adminApi.POST("/admin/v1/payment-orders/{id}/resolve-closed", {
          params: { path: { id: lateOrderId } },
          body: { action, transfer_ids: selectedIds, note: note.trim() },
        }),
      );
    },
    onSuccess: (_, action) => {
      toast.push(action === "fulfill" ? t.st_paid : t.st_treasury_only, "ok");
      advance(selectedIds);
      setLateOrderId(null);
      setSelectedIds([]);
      setNote("");
      invalidateAll();
    },
    onError: (e) => toast.push(extractErrorMessage(e), "danger"),
  });

  const rejectMut = useMutation({
    mutationFn: async () => {
      if (!rejecting) return;
      return unwrap(
        await adminApi.POST("/admin/v1/transfers/{id}/reject", {
          params: { path: { id: rejecting.id } },
          body: { note: note.trim(), quarantine_address: quarantineAddr },
        }),
      );
    },
    onSuccess: (updated) => {
      toast.push(t.st_rejected, "ok");
      if (updated) advance([updated.id]);
      setRejecting(null);
      setNote("");
      invalidateAll();
    },
    onError: (e) => toast.push(extractErrorMessage(e), "danger"),
  });

  return (
    <>
      <Workbench view={view} kind="reviews">
        <Card className="overflow-hidden">
          {items.length === 0 && !loading ? (
            <EmptyState
              icon={<CheckCircle2 className="h-5 w-5 text-[var(--ph-ok-dot)]" />}
              title={filtered ? t.noData : t.noPendingReviews}
              description={filtered ? undefined : t.noPendingReviewsSub}
            />
          ) : (
            <div className="overflow-x-auto">
              <table className="w-full border-collapse text-left text-[13px]">
                <thead>
                  <tr className="border-b border-[var(--ph-border)] bg-[var(--ph-surface-muted)] text-[11px] font-medium uppercase tracking-wide text-[var(--ph-ink-muted)]">
                    <th className="px-4 py-2.5">{locale === "en" ? "Waiting" : "已等待"}</th>
                    <th className="px-4 py-2.5">{t.colApp}</th>
                    <th className="px-4 py-2.5">{t.colAsset}</th>
                    <th className="px-4 py-2.5">{t.reasonKyt}</th>
                    <th className="px-4 py-2.5">{t.colFrom}</th>
                    <th className="px-4 py-2.5 text-right">{t.colAmount}</th>
                    <th className="px-4 py-2.5 text-right">{t.actions}</th>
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
                        className="px-4 py-3 font-mono-num text-xs text-[var(--ph-ink-muted)] whitespace-nowrap"
                      >
                        <time title={formatTimestamp(tx.created_at, locale)}>{waitTime(tx.created_at, locale)}</time>
                      </td>
                      <td data-field="primary" className="px-4 py-3 font-medium">
                        {appName(tx.app_id)}
                      </td>
                      <td data-field="sub" className="px-4 py-3 whitespace-nowrap">
                        <div className="inline-flex items-center gap-1.5">
                          <ChainIcon chain={tx.chain_code} className="h-4 w-4" />
                          <TokenIcon symbol={tx.token_symbol} className="h-3.5 w-3.5" />
                          <span className="text-xs font-medium">{tx.token_symbol}</span>
                          <span className="text-xs text-[var(--ph-ink-muted)]">{tx.chain_code.toUpperCase()}</span>
                        </div>
                      </td>
                      <td data-field="status" className="px-4 py-3">
                        <div className="flex flex-wrap items-center gap-1.5">
                          <Badge tone={tx.kyt_status === "flagged" ? "danger" : "warn"} dot>
                            {formatReason(tx.manual_reason)}
                          </Badge>
                          {tx.kyt_summary && (
                            <span className="max-w-[180px] truncate text-[11px] text-[var(--ph-ink-muted)]">
                              {tx.kyt_summary}
                            </span>
                          )}
                        </div>
                      </td>
                      <td data-field="extra" className="px-4 py-3">
                        <AddressPill
                          value={tx.from_address}
                          explorerUrl={explorerAddrUrl(tx.chain_code, tx.from_address)}
                        />
                      </td>
                      <td data-field="value" className="px-4 py-3 text-right">
                        <MoneyAmount micro={tx.amount_micro_usd} className="text-[13px] font-medium" />
                      </td>
                      <td data-field="extra" className="px-4 py-3 text-right whitespace-nowrap">
                        <button
                          className="text-[var(--ph-primary)] cursor-pointer"
                          type="button"
                          onClick={() => view.select(tx.id)}
                        >
                          {locale === "en" ? "Review" : "核对"} ›
                        </button>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </Card>

        <Inspector
          recordId={view.id}
          busy={activity.isLoading}
          query={activity}
          open={Boolean(inspect)}
          onOpenChange={(o) => !o && view.select("")}
          footer={
            inspect && inspect.status === "manual_review" && activity.isSuccess ? (
              <div className="flex flex-wrap items-center gap-1.5">
                {inspect.kyt_status === "error" && (
                  <Button
                    variant="secondary"
                    size="sm"
                    disabled={recheckMut.isPending}
                    onClick={() => recheckMut.mutate(inspect.id)}
                  >
                    <RefreshCw className="h-3 w-3" />
                    <span>{t.recheckKyt}</span>
                  </Button>
                )}
                {inspect.closed_order && inspect.can_approve && (
                  <Button
                    variant="secondary"
                    size="sm"
                    onClick={() => {
                      setLateOrderId(inspect.owner_id);
                      setSelectedIds([inspect.id]);
                      setNote("");
                    }}
                  >
                    {t.lateTitle}
                  </Button>
                )}
                {!inspect.closed_order && inspect.can_approve && (
                  <Button
                    variant="secondary"
                    size="sm"
                    onClick={() => {
                      setApproving(inspect);
                      setNote("");
                    }}
                  >
                    {t.approve}
                  </Button>
                )}
                <Button
                  variant="danger"
                  size="sm"
                  onClick={() => {
                    setRejecting(inspect);
                    setNote("");
                    setQuarantineAddr(true);
                  }}
                >
                  {t.reject}
                </Button>
              </div>
            ) : undefined
          }
          title={inspect ? appName(inspect.app_id) + " · " + formatReason(inspect.manual_reason) : ""}
          subtitle={inspect ? <span className="font-mono-num">{inspect.id}</span> : undefined}
        >
          {inspect && (
            <div className="space-y-4 text-xs">
              <div className="flex items-center justify-between rounded-xl border border-[var(--ph-border)] bg-[var(--ph-surface-muted)] p-3.5">
                <MoneyAmount
                  micro={inspect.amount_micro_usd}
                  suffix={inspect.token_symbol}
                  className="text-xl font-semibold"
                />
                <div className="grid justify-items-end gap-1">
                  <StatusBadge status={inspect.status} />
                  <span>
                    {t.colKyt} · {formatStatus(inspect.kyt_status)}
                  </span>
                </div>
              </div>
              {inspect.kyt_summary && <p className="text-[var(--ph-ink-secondary)]">{inspect.kyt_summary}</p>}
              <Activity query={activity} tx={inspect} />
              <div className="space-y-2 rounded-xl border border-[var(--ph-border)] p-3.5">
                <div className="flex justify-between gap-2">
                  <span className="text-[var(--ph-ink-muted)]">{t.colTxHash}</span>
                  <AddressPill
                    value={inspect.tx_hash}
                    explorerUrl={explorerTxUrl(inspect.chain_code, inspect.tx_hash)}
                  />
                </div>
                <div className="flex justify-between gap-2">
                  <span className="text-[var(--ph-ink-muted)]">{t.colFrom}</span>
                  <AddressPill
                    value={inspect.from_address}
                    explorerUrl={explorerAddrUrl(inspect.chain_code, inspect.from_address)}
                  />
                </div>
                <div className="flex justify-between gap-2">
                  <span className="text-[var(--ph-ink-muted)]">{t.colTo}</span>
                  <AddressPill
                    value={inspect.to_address}
                    explorerUrl={explorerAddrUrl(inspect.chain_code, inspect.to_address)}
                  />
                </div>
              </div>
              <div>
                <div className="mb-1.5 text-[11px] font-semibold uppercase tracking-wide text-[var(--ph-ink-muted)]">
                  {t.rawEvidence}
                </div>
                <pre className="max-h-72 overflow-auto rounded-xl border border-[var(--ph-border)] bg-[var(--ph-surface-muted)] p-3 font-mono-num text-[11px]">
                  {prettyJSON(inspect.kyt_detail_json)}
                </pre>
              </div>
            </div>
          )}
        </Inspector>
      </Workbench>

      <Modal
        open={Boolean(lateOrderId)}
        onOpenChange={(open) => {
          if (!open) {
            setLateOrderId(null);
            setSelectedIds([]);
          }
        }}
        title={t.lateTitle}
        size="md"
      >
        <div className="space-y-4 text-xs">
          {lateReviewQ.isLoading ? (
            <div className="py-6 text-center text-[var(--ph-ink-muted)]">{t.loading}</div>
          ) : lateReviewQ.isError ? (
            <QueryFailure query={lateReviewQ} />
          ) : (
            <>
              {lateOrder && (
                <div className="space-y-2 rounded-xl border border-[var(--ph-border)] bg-[var(--ph-surface-muted)] p-3.5">
                  <div className="flex items-center justify-between gap-2">
                    <span className="font-mono-num font-semibold text-[var(--ph-ink)]">
                      {lateOrder.external_order_id}
                    </span>
                    <Badge tone="neutral">
                      {lateOrder.closed_reason === "expired" ? t.closedExpired : t.closedCancelled}
                    </Badge>
                  </div>
                  <div className="font-mono-num text-[11px] text-[var(--ph-ink-muted)]">{lateOrder.id}</div>
                  <div className="grid grid-cols-3 gap-2 border-t border-[var(--ph-border)] pt-2">
                    <div>
                      <div className="text-[10.5px] text-[var(--ph-ink-muted)]">{t.orderAmountDue}</div>
                      <MoneyAmount micro={lateOrder.amount_micro_usd} className="font-semibold" />
                    </div>
                    <div>
                      <div className="text-[10.5px] text-[var(--ph-ink-muted)]">{t.orderTolerance}</div>
                      <MoneyAmount micro={lateOrder.tolerance_micro_usd} className="font-medium" />
                    </div>
                    <div>
                      <div className="text-[10.5px] text-[var(--ph-ink-muted)]">{t.minFulfillAmount}</div>
                      <MoneyAmount micro={minFulfillMicro} className="font-semibold" />
                    </div>
                  </div>
                </div>
              )}

              <p className="leading-relaxed text-[var(--ph-ink-muted)]">{t.lateHint}</p>

              <div className="max-h-56 divide-y divide-[var(--ph-border)] overflow-auto rounded-lg border border-[var(--ph-border)]">
                {lateTransfers.map((row) => (
                  <label
                    key={row.id}
                    className="flex cursor-pointer items-center gap-2 p-3 hover:bg-[var(--ph-surface-muted)]/60"
                  >
                    <input
                      type="checkbox"
                      checked={selectedIds.includes(row.id)}
                      onChange={(e) =>
                        setSelectedIds(
                          e.target.checked
                            ? Array.from(new Set([...selectedIds, row.id]))
                            : selectedIds.filter((id) => id !== row.id),
                        )
                      }
                    />
                    <ChainIcon chain={row.chain_code} className="h-4 w-4 shrink-0" />
                    <span className="min-w-0 flex-1 truncate font-mono-num" title={row.tx_hash}>
                      {row.tx_hash.slice(0, 8)}…{row.tx_hash.slice(-6)} #{row.log_index}
                    </span>
                    <MoneyAmount micro={row.amount_micro_usd} suffix={row.token_symbol} />
                  </label>
                ))}
              </div>

              <div className="space-y-1">
                <div className="flex items-center justify-between font-medium">
                  <span>{t.selectedTotal}</span>
                  <MoneyAmount micro={selectedTotalMicro} className="text-sm font-semibold" />
                </div>
                {lateOrder && selectedIds.length > 0 && !meetsFulfillThreshold && (
                  <p className="text-[11px] text-[var(--ph-warn-ink)]">{t.shortfallHint}</p>
                )}
              </div>

              <label className="block">
                <span className="mb-1 block font-medium text-[var(--ph-ink-secondary)]">{t.note}</span>
                <input
                  className="w-full rounded-lg border border-[var(--ph-border)] px-3 py-2 outline-none focus:border-[var(--ph-primary)]"
                  value={note}
                  onChange={(e) => setNote(e.target.value)}
                  required
                />
              </label>

              <div className="flex flex-wrap justify-end gap-2">
                <Button
                  size="sm"
                  variant="secondary"
                  onClick={() => resolveMut.mutate("recover")}
                  disabled={!note.trim() || !selectedIds.length || resolveMut.isPending}
                >
                  {t.recover}
                </Button>
                <Button
                  size="sm"
                  onClick={() => resolveMut.mutate("fulfill")}
                  disabled={!note.trim() || !selectedIds.length || !meetsFulfillThreshold || resolveMut.isPending}
                >
                  {t.fulfill}
                </Button>
              </div>
            </>
          )}
        </div>
      </Modal>

      {/* Approve Modal */}
      <Modal
        open={Boolean(approving)}
        onOpenChange={(o) => !o && setApproving(null)}
        title={t.approveTitle}
        size="sm"
        description={
          approving
            ? [
                appName(approving.app_id),
                approving.amount_usd + " " + approving.token_symbol,
                approving.chain_code.toUpperCase(),
                approving.id,
              ].join(" · ")
            : undefined
        }
      >
        <form
          onSubmit={(e) => {
            e.preventDefault();
            approveMut.mutate();
          }}
          className="space-y-3.5"
        >
          <div>
            <label className="mb-1 block text-xs font-medium text-[var(--ph-ink-secondary)]">{t.note}</label>
            <input
              value={note}
              onChange={(e) => setNote(e.target.value)}
              required
              className="w-full rounded-lg border border-[var(--ph-border)] px-3 py-2 text-xs outline-none focus:border-[var(--ph-primary)]"
            />
          </div>
          <div className="flex justify-end gap-2">
            <Button type="button" variant="secondary" size="sm" onClick={() => setApproving(null)}>
              {t.cancel}
            </Button>
            <Button type="submit" size="sm" disabled={approveMut.isPending || !note.trim()}>
              {t.approve}
            </Button>
          </div>
        </form>
      </Modal>

      {/* Reject Modal */}
      <Modal
        open={Boolean(rejecting)}
        onOpenChange={(o) => !o && setRejecting(null)}
        title={t.rejectTitle}
        size="sm"
        description={
          rejecting
            ? [
                appName(rejecting.app_id),
                rejecting.amount_usd + " " + rejecting.token_symbol,
                rejecting.chain_code.toUpperCase(),
                rejecting.id,
              ].join(" · ")
            : undefined
        }
      >
        <form
          onSubmit={(e) => {
            e.preventDefault();
            rejectMut.mutate();
          }}
          className="space-y-3.5"
        >
          <div className="flex items-start justify-between gap-3 rounded-lg border border-[var(--ph-border)] bg-[var(--ph-surface-muted)] p-3">
            <div>
              <div className="text-xs font-medium text-[var(--ph-ink)]">{t.rejectQuarantineToggle}</div>
              <div className="mt-0.5 text-[11px] leading-relaxed text-[var(--ph-ink-muted)]">
                {t.rejectQuarantineDesc}
              </div>
            </div>
            {rejecting?.closed_order && rejecting.can_approve ? (
              <span className="text-red-700">{t.closedWarning}</span>
            ) : (
              <Switch checked={quarantineAddr} onCheckedChange={setQuarantineAddr} />
            )}
          </div>
          <div>
            <label className="mb-1 block text-xs font-medium text-[var(--ph-ink-secondary)]">{t.note}</label>
            <input
              value={note}
              onChange={(e) => setNote(e.target.value)}
              required
              className="w-full rounded-lg border border-[var(--ph-border)] px-3 py-2 text-xs outline-none focus:border-[var(--ph-primary)]"
            />
          </div>
          <div className="flex justify-end gap-2">
            <Button type="button" variant="secondary" size="sm" onClick={() => setRejecting(null)}>
              {t.cancel}
            </Button>
            <Button type="submit" variant="danger-solid" size="sm" disabled={rejectMut.isPending || !note.trim()}>
              {t.reject}
            </Button>
          </div>
        </form>
      </Modal>
    </>
  );
}

function QuarantineTab({ items, loading }: { items: QuarantinedReceiverView[]; loading: boolean }) {
  const { t, locale } = useAdminI18n();
  const toast = useToast();
  const qc = useQueryClient();

  const [target, setTarget] = React.useState<QuarantinedReceiverView | null>(null);
  const [note, setNote] = React.useState("");

  function invalidate() {
    qc.invalidateQueries({ queryKey: ["admin-compliance-quarantined"] });
    qc.invalidateQueries({ queryKey: ["admin-overview"] });
  }

  const actionMut = useMutation({
    mutationFn: async () => {
      if (!target) return;
      return unwrap(
        await adminApi.POST("/admin/v1/receivers/{id}/rotate", {
          params: { path: { id: target.id } },
          body: { reason: note.trim() || undefined },
        }),
      );
    },
    onSuccess: () => {
      toast.push(t.rotateAddr, "ok");
      setTarget(null);
      setNote("");
      invalidate();
    },
    onError: (e) => toast.push(extractErrorMessage(e), "danger"),
  });

  return (
    <>
      <Card className="overflow-hidden">
        {items.length === 0 && !loading ? (
          <EmptyState
            icon={<ShieldCheck className="h-5 w-5 text-[var(--ph-ok-dot)]" />}
            title={t.noQuarantined}
            description={t.noQuarantinedSub}
          />
        ) : (
          <div className="overflow-x-auto">
            <table className="grouped-table w-full border-collapse text-left text-[13px]">
              <thead>
                <tr className="border-b border-[var(--ph-border)] bg-[var(--ph-surface-muted)] text-[11px] font-medium uppercase tracking-wide text-[var(--ph-ink-muted)]">
                  <th className="px-4 py-2.5">{t.colQuarantinedAddr}</th>
                  <th className="px-4 py-2.5">{t.colApp}</th>
                  <th className="px-4 py-2.5">{t.owner}</th>
                  <th className="px-4 py-2.5">{t.reason}</th>
                  <th className="px-4 py-2.5">{t.colTime}</th>
                  <th className="px-4 py-2.5 text-right">{t.actions}</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-[var(--ph-border)]">
                {items.map((r) => (
                  <tr key={r.id} className="hover:bg-[var(--ph-surface-muted)]/60">
                    <td data-label={t.colQuarantinedAddr} className="px-4 py-3">
                      <AddressPill value={r.address} head={8} tail={6} />
                    </td>
                    <td data-label={t.colApp} className="px-4 py-3 text-xs text-[var(--ph-ink-secondary)]">
                      {r.app_name}
                    </td>
                    <td data-label={t.owner} className="px-4 py-3 font-mono-num text-xs text-[var(--ph-ink-muted)]">
                      {r.owner_kind} · {r.owner_id}
                    </td>
                    <td data-label={t.reason} className="px-4 py-3">
                      <Badge tone="danger" dot>
                        {r.quarantine_reason || "flagged"}
                      </Badge>
                    </td>
                    <td data-label={t.colTime} className="px-4 py-3 font-mono-num text-xs text-[var(--ph-ink-muted)]">
                      {formatTimestamp(r.quarantined_at, locale)}
                    </td>
                    <td data-label={t.actions} className="px-4 py-3 text-right whitespace-nowrap">
                      <div className="inline-flex items-center gap-1.5">
                        {r.can_replace && (
                          <Button
                            variant="secondary"
                            size="xs"
                            onClick={() => {
                              setTarget(r);
                              setNote("");
                            }}
                          >
                            <RotateCw className="h-3 w-3" />
                            <span>{t.rotateAddr}</span>
                          </Button>
                        )}
                      </div>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </Card>

      <Modal
        open={Boolean(target)}
        onOpenChange={(o) => !o && setTarget(null)}
        title={t.rotateTitle}
        description={t.rotateDesc}
        size="sm"
      >
        <form
          onSubmit={(e) => {
            e.preventDefault();
            actionMut.mutate();
          }}
          className="space-y-3.5"
        >
          <div>
            <label className="mb-1 block text-xs font-medium text-[var(--ph-ink-secondary)]">{t.note}</label>
            <input
              value={note}
              onChange={(e) => setNote(e.target.value)}
              className="w-full rounded-lg border border-[var(--ph-border)] px-3 py-2 text-xs outline-none focus:border-[var(--ph-primary)]"
            />
          </div>
          <div className="flex justify-end gap-2">
            <Button type="button" variant="secondary" size="sm" onClick={() => setTarget(null)}>
              {t.cancel}
            </Button>
            <Button type="submit" size="sm" disabled={actionMut.isPending}>
              {t.confirm}
            </Button>
          </div>
        </form>
      </Modal>
    </>
  );
}
