import { Link } from "react-router";
import { useFilter, useInspection, Workbench, Inspector } from "../components/Workbench";
import { useAppScope } from "../lib/scope";
import { QueryFailure } from "../components/QueryFailure";

import React from "react";
import { useInfiniteQuery, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { RotateCcw, Webhook } from "lucide-react";
import { Badge, Button, Card, EmptyState, Modal, useToast } from "@payhex/ui";
import { formatTimestamp, shortHash } from "@payhex/shared";
import { adminApi, extractErrorMessage, prettyJSON, unwrap, type WebhookDeliveryView } from "../lib/client";
import { useAdminI18n } from "../lib/i18n";
import { StatusBadge } from "../components/StatusBadge";

const WEBHOOK_EVENTS = [
  "deposit.credited",
  "deposit.below_minimum",
  "deposit.manual_review",
  "address.quarantined",
  "order.partial",
  "order.paid",
  "order.expired",
] as const;

function RelatedRecord({ delivery }: { delivery: WebhookDeliveryView }) {
  const { t } = useAdminI18n();
  try {
    const { data } = JSON.parse(delivery.payload_json);
    if (typeof data.transfer_id === "string" && data.transfer_id) {
      return (
        <Link className="text-[var(--ph-primary)]" to={"/transfers?inspect=" + encodeURIComponent(data.transfer_id)}>
          {t.navTransfers} →
        </Link>
      );
    }
    if (typeof data.order_id === "string" && data.order_id) {
      return (
        <Link className="text-[var(--ph-primary)]" to={"/orders?inspect=" + encodeURIComponent(data.order_id)}>
          {t.navOrders} →
        </Link>
      );
    }
  } catch {
    /* Keep the original payload available for inspection. */
  }
  return null;
}

export function WebhooksPage() {
  const { t, locale } = useAdminI18n();
  const toast = useToast();
  const qc = useQueryClient();

  const appId = useAppScope();
  const [status, setStatus] = useFilter("status");
  const [eventType, setEventType] = useFilter("event");
  const view = useInspection();

  const appsQ = useQuery({
    queryKey: ["admin-apps"],
    queryFn: async () => unwrap(await adminApi.GET("/admin/v1/apps")).data ?? [],
  });
  const apps = appsQ.data ?? [];
  const appNameMap = React.useMemo(() => Object.fromEntries(apps.map((a) => [a.id, a.name])), [apps]);

  const webhooksQ = useInfiniteQuery({
    queryKey: ["admin-webhooks", appId, status, eventType],
    refetchInterval: 15000,
    initialPageParam: "",
    queryFn: async ({ pageParam }) =>
      unwrap(
        await adminApi.GET("/admin/v1/webhooks", {
          params: {
            query: {
              app_id: appId || undefined,
              status: status || undefined,
              event_type: eventType || undefined,
              cursor: pageParam || undefined,
              limit: 40,
            },
          },
        }),
      ),
    getNextPageParam: (lastPage) => (lastPage.has_more ? lastPage.next_cursor || undefined : undefined),
  });

  const items = webhooksQ.data?.pages.flatMap((p) => p.data ?? []) ?? [];
  const inList = items.find((item) => item.id === view.id);
  // The bookmarked record may be outside the first page.
  const restored = useQuery({
    queryKey: ["admin-webhooks", appId, { record: view.id }],
    enabled: Boolean(view.id && !inList && webhooksQ.isSuccess),
    refetchInterval: (query) => (query.state.data?.status === "pending" ? 15000 : false),
    queryFn: async () =>
      unwrap(
        await adminApi.GET("/admin/v1/webhooks", {
          params: { query: { app_id: appId || undefined, delivery_id: view.id } },
        }),
      ).data?.find((row) => row.id === view.id) ?? null,
  });
  const selected = inList ?? restored.data;

  const [replaying, setReplaying] = React.useState<WebhookDeliveryView | null>(null);
  const replayMut = useMutation({
    mutationFn: async (id: string) =>
      unwrap(await adminApi.POST("/admin/v1/webhooks/{id}/replay", { params: { path: { id } } })),
    onSuccess: () => {
      toast.push(t.replayedOk, "ok");
      setReplaying(null);
      qc.invalidateQueries({ queryKey: ["admin-webhooks"] });
      qc.invalidateQueries({ queryKey: ["admin-overview"] });
      qc.invalidateQueries({ queryKey: ["admin-activity"] });
    },
    onError: (e) => toast.push(extractErrorMessage(e), "danger"),
  });

  const failed = [webhooksQ, appsQ].find((q) => q.isError);
  if (failed) return <QueryFailure query={failed} />;

  return (
    <div className="space-y-5">
      <div>
        <h1 className="text-xl font-semibold tracking-tight text-[var(--ph-ink)]">{t.webhooksTitle}</h1>
        <p className="mt-0.5 text-[13px] text-[var(--ph-ink-muted)]">{t.webhooksSub}</p>
      </div>

      <div className="flex flex-wrap items-center gap-2">
        <select
          value={status}
          onChange={(e) => setStatus(e.target.value)}
          className="h-8 rounded-lg border border-[var(--ph-border)] bg-white px-2.5 text-xs outline-none focus:border-[var(--ph-primary)]"
        >
          <option value="">
            {t.status}: {t.all}
          </option>
          <option value="delivered">{t.st_delivered}</option>
          <option value="pending">{t.st_pending}</option>
          <option value="exhausted">{t.st_exhausted}</option>
        </select>
        <select
          value={eventType}
          onChange={(e) => setEventType(e.target.value)}
          className="h-8 rounded-lg border border-[var(--ph-border)] bg-white px-2.5 text-xs outline-none focus:border-[var(--ph-primary)]"
        >
          <option value="">
            {t.colEvent}: {t.all}
          </option>
          {WEBHOOK_EVENTS.map((ev) => (
            <option key={ev} value={ev}>
              {ev}
            </option>
          ))}
        </select>
      </div>

      <Workbench view={view} kind="webhooks">
        <Card className="overflow-hidden">
          {items.length === 0 && !webhooksQ.isLoading ? (
            <EmptyState icon={<Webhook className="h-5 w-5" />} title={t.noData} />
          ) : (
            <div className="overflow-x-auto">
              <table className="w-full border-collapse text-left text-[13px]">
                <thead>
                  <tr className="border-b border-[var(--ph-border)] bg-[var(--ph-surface-muted)] text-[11px] font-medium uppercase tracking-wide text-[var(--ph-ink-muted)]">
                    <th className="px-4 py-2.5">{t.colTime}</th>
                    <th className="px-4 py-2.5">{t.colEvent}</th>
                    <th className="px-4 py-2.5">{t.colApp}</th>
                    <th className="px-4 py-2.5">{t.status}</th>
                    <th className="px-4 py-2.5 text-right">{t.colHttp}</th>
                    <th className="px-4 py-2.5 text-right">{t.colAttempts}</th>
                    <th className="px-4 py-2.5 text-right">{t.actions}</th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-[var(--ph-border)]">
                  {items.map((w) => (
                    <tr key={w.id} {...view.row(w.id)} className="cursor-pointer hover:bg-[var(--ph-surface-muted)]/70">
                      <td
                        data-field="date"
                        className="px-4 py-2.5 font-mono-num text-xs text-[var(--ph-ink-muted)] whitespace-nowrap"
                      >
                        {formatTimestamp(w.created_at, locale)}
                      </td>
                      <td data-field="primary" className="px-4 py-2.5">
                        <Badge tone="neutral" className="font-mono-num">
                          {w.event_type}
                        </Badge>
                      </td>
                      <td data-field="sub" className="px-4 py-2.5 text-xs text-[var(--ph-ink-secondary)]">
                        {appNameMap[w.app_id] ?? shortHash(w.app_id)}
                      </td>
                      <td data-field="status" className="px-4 py-2.5">
                        <StatusBadge status={w.status} />
                      </td>
                      <td data-field="extra" className="px-4 py-2.5 text-right font-mono-num text-xs">
                        {w.last_http_status > 0 ? w.last_http_status : "—"}
                      </td>
                      <td
                        data-field="extra"
                        className="px-4 py-2.5 text-right font-mono-num text-xs text-[var(--ph-ink-secondary)]"
                      >
                        {w.attempts}
                      </td>
                      <td data-field="extra" className="px-4 py-2.5 text-right">
                        <Button
                          variant="secondary"
                          size="xs"
                          disabled={replayMut.isPending}
                          onClick={() => setReplaying(w)}
                        >
                          <RotateCcw className="h-3 w-3" />
                          <span>{t.replay}</span>
                        </Button>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
          {webhooksQ.hasNextPage && (
            <div className="border-t border-[var(--ph-border)] px-4 py-2.5 text-center">
              <Button
                variant="ghost"
                size="sm"
                onClick={() => webhooksQ.fetchNextPage()}
                disabled={webhooksQ.isFetchingNextPage}
              >
                {t.loadMore}
              </Button>
            </div>
          )}
        </Card>
        <Inspector
          recordId={view.id}
          busy={webhooksQ.isLoading || restored.isLoading}
          query={restored}
          open={Boolean(selected)}
          onOpenChange={(o) => !o && view.select("")}
          title={selected?.event_type ?? ""}
          subtitle={selected ? <span className="font-mono-num">{selected.event_id}</span> : undefined}
          footer={
            selected ? (
              <Button
                size="sm"
                className="w-full"
                disabled={replayMut.isPending}
                onClick={() => setReplaying(selected)}
              >
                <RotateCcw className="h-3.5 w-3.5" />
                <span>{t.replay}</span>
              </Button>
            ) : undefined
          }
        >
          {selected && (
            <div className="space-y-4 text-xs">
              <div className="flex items-center justify-between rounded-xl border border-[var(--ph-border)] bg-[var(--ph-surface-muted)] p-3.5">
                <StatusBadge status={selected.status} />
                <span className="font-mono-num text-[var(--ph-ink-secondary)]">
                  HTTP {selected.last_http_status || "—"} · {selected.attempts} {t.attemptsSuffix}
                </span>
              </div>
              <RelatedRecord delivery={selected} />
              {selected.last_error && (
                <div>
                  <div className="mb-1 text-[11px] font-semibold uppercase tracking-wide text-[var(--ph-danger-ink)]">
                    {t.lastError}
                  </div>
                  <div className="rounded-xl border border-[#fecdca] bg-[var(--ph-danger-bg)] p-3 font-mono-num text-[11px] text-[var(--ph-danger-ink)]">
                    {selected.last_error}
                  </div>
                </div>
              )}
              <div>
                <div className="mb-1 text-[11px] font-semibold uppercase tracking-wide text-[var(--ph-ink-muted)]">
                  {t.payloadJson}
                </div>
                <pre className="max-h-80 overflow-auto rounded-xl border border-[var(--ph-border)] bg-[var(--ph-surface-muted)] p-3 font-mono-num text-[11px]">
                  {prettyJSON(selected.payload_json)}
                </pre>
              </div>
            </div>
          )}
        </Inspector>
      </Workbench>

      <Modal
        closeLabel={t.close}
        open={Boolean(replaying)}
        onOpenChange={(o) => !o && setReplaying(null)}
        title={t.replay}
        description={
          replaying
            ? locale === "en"
              ? `Resend ${replaying.event_type} (${replaying.event_id}) to the merchant endpoint?`
              : `确认重新向商户回调地址发送 ${replaying.event_type}（${replaying.event_id}）？`
            : undefined
        }
        size="sm"
      >
        <div className="flex justify-end gap-2 pt-2">
          <Button type="button" variant="secondary" size="sm" onClick={() => setReplaying(null)}>
            {t.cancel}
          </Button>
          <Button
            type="button"
            variant="primary"
            size="sm"
            disabled={!replaying || replayMut.isPending}
            onClick={() => replaying && replayMut.mutate(replaying.id)}
          >
            <RotateCcw className="h-3.5 w-3.5" />
            <span>{t.replay}</span>
          </Button>
        </div>
      </Modal>
    </div>
  );
}
