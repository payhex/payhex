import { useFilter, useInspection, Workbench, Inspector } from "../components/Workbench";
import { useAppScope, scopeParams } from "../lib/scope";
import { QueryFailure } from "../components/QueryFailure";
import { useNavigate, useParams } from "react-router";
import React from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { CheckCircle2, Download, RefreshCw, Shield, SlidersHorizontal, Wallet, Wrench } from "lucide-react";
import {
  AddressPill,
  Badge,
  Button,
  Card,
  ChainIcon,
  CopyButton,
  Drawer,
  EmptyState,
  Modal,
  MoneyAmount,
  Switch,
  Tabs,
  TokenIcon,
  useToast,
} from "@payhex/ui";
import { formatTimestamp, shortHash } from "@payhex/shared";
import {
  ApiError,
  adminApi,
  downloadTextFile,
  explorerAddrUrl,
  explorerTxUrl,
  extractErrorMessage,
  unwrap,
  usdToMicro,
  type OfflineBatchPlan,
  type SweepBatchView,
  type SweepSummaryGroup,
} from "../lib/client";
import { useAdminI18n } from "../lib/i18n";
import { StatusBadge } from "../components/StatusBadge";

interface ExportContinuation {
  group: Pick<SweepSummaryGroup, "app_id" | "chain_code" | "token_symbol">;
  nextReceiver: string;
  skippedCount: string;
  message: string;
}

export function TreasuryPage() {
  const appId = useAppScope();
  const { t, locale, formatStatus } = useAdminI18n();
  const toast = useToast();
  const qc = useQueryClient();

  const [policyOpen, setPolicyOpen] = React.useState(false);
  const [offlinePlan, setOfflinePlan] = React.useState<OfflineBatchPlan | null>(null);
  const [exportContinuation, setExportContinuation] = React.useState<ExportContinuation | null>(null);
  const [confirmTxHash, setConfirmTxHash] = React.useState("");
  const [confirmNote, setConfirmNote] = React.useState("");
  const [confirmAckCrossChain, setConfirmAckCrossChain] = React.useState(false);
  const [standaloneConfirmOpen, setStandaloneConfirmOpen] = React.useState(false);
  const [standaloneChain, setStandaloneChain] = React.useState("bsc");
  const [standaloneTxHash, setStandaloneTxHash] = React.useState("");
  const [standaloneNote, setStandaloneNote] = React.useState("");
  const [standaloneAckCrossChain, setStandaloneAckCrossChain] = React.useState(false);
  const view = useInspection();
  const [resolveBatch, setResolveBatch] = React.useState<SweepBatchView | null>(null);
  const [resolveTxHash, setResolveTxHash] = React.useState("");
  const [resolveNote, setResolveNote] = React.useState("");
  const [resolveAckCrossChain, setResolveAckCrossChain] = React.useState(false);
  const navigate = useNavigate();
  const { tab } = useParams();
  const history = tab === "history";
  const [batchStatusFilter, setBatchStatusFilter] = useFilter("status");

  const summaryQ = useQuery({
    enabled: !history,
    queryKey: ["admin-sweep-summary", appId],
    queryFn: async () => unwrap(await adminApi.GET("/admin/v1/sweeps/summary", scopeParams(appId))),
  });

  const batchesQ = useQuery({
    enabled: history,
    queryKey: ["admin-sweep-batches", appId, batchStatusFilter],
    queryFn: async () =>
      unwrap(
        await adminApi.GET("/admin/v1/sweeps/batches", {
          params: { query: { app_id: appId || undefined, status: batchStatusFilter || undefined, limit: 80 } },
        }),
      ).data ?? [],
  });

  const batches = batchesQ.data ?? [];
  const inList = batches.find((item) => item.id === view.id);
  const restored = useQuery({
    queryKey: ["admin-sweep-batches", appId, { record: view.id }],
    enabled: history && Boolean(view.id && !inList && batchesQ.isSuccess),
    queryFn: async () =>
      unwrap(
        await adminApi.GET("/admin/v1/sweeps/batches/{id}", {
          params: { path: { id: view.id }, query: { app_id: appId || undefined } },
        }),
      ),
  });
  const selectedBatch = inList ?? restored.data;
  const evidenceQ = useQuery({
    queryKey: ["admin-sweep-evidence", selectedBatch?.id],
    enabled: Boolean(selectedBatch) && selectedBatch?.status !== "voided",
    retry: false,
    queryFn: async () =>
      unwrap(
        await adminApi.GET("/admin/v1/sweeps/batches/{id}/evidence", {
          params: { path: { id: selectedBatch!.id } },
        }),
      ),
  });

  const appsQ = useQuery({
    queryKey: ["admin-apps"],
    queryFn: async () => unwrap(await adminApi.GET("/admin/v1/apps")).data ?? [],
  });
  const appNameMap = React.useMemo(
    () => Object.fromEntries((appsQ.data ?? []).map((a) => [a.id, a.name])),
    [appsQ.data],
  );

  const settingsQ = useQuery({
    queryKey: ["admin-settings"],
    queryFn: async () => unwrap(await adminApi.GET("/admin/v1/settings")),
  });

  const [autoEnabled, setAutoEnabled] = React.useState(true);
  const [thresholdUsd, setThresholdUsd] = React.useState("50.00");

  React.useEffect(() => {
    if (!settingsQ.data) return;
    setAutoEnabled(settingsQ.data.auto_sweep_enabled);
    setThresholdUsd(settingsQ.data.sweep_threshold_usd);
  }, [settingsQ.data]);

  function refreshAll() {
    qc.invalidateQueries({ queryKey: ["admin-sweep-summary"] });
    qc.invalidateQueries({ queryKey: ["admin-sweep-batches"] });
    qc.invalidateQueries({ queryKey: ["admin-overview"] });
    qc.invalidateQueries({ queryKey: ["admin-transfers"] });
  }

  const exportMut = useMutation({
    mutationFn: async (g: Pick<SweepSummaryGroup, "app_id" | "chain_code" | "token_symbol"> & { after?: string }) =>
      unwrap(
        await adminApi.POST("/admin/v1/sweeps/offline-export", {
          body: { app_id: g.app_id, chain: g.chain_code, token_symbol: g.token_symbol, after: g.after },
        }),
      ),
    onSuccess: (plan) => {
      setExportContinuation(null);
      setOfflinePlan(plan);
      setConfirmTxHash("");
      setConfirmNote("");
      setConfirmAckCrossChain(false);
    },
    onError: (e, vars) => {
      if (e instanceof ApiError) {
        const nextReceiver = e.detailValue("next_receiver");
        if (nextReceiver) {
          setExportContinuation({
            group: { app_id: vars.app_id, chain_code: vars.chain_code, token_symbol: vars.token_symbol },
            nextReceiver,
            skippedCount: e.detailValue("skipped_count"),
            message: e.message,
          });
        }
      }
      toast.push(extractErrorMessage(e), "danger");
    },
  });

  const confirmOfflineMut = useMutation({
    mutationFn: async ({
      chain,
      txHash,
      note,
      ackCrossChain,
    }: {
      chain: string;
      txHash: string;
      note?: string;
      ackCrossChain?: boolean;
    }) =>
      unwrap(
        await adminApi.POST("/admin/v1/sweeps/offline-confirm", {
          body: {
            chain,
            tx_hash: txHash.trim(),
            note: note?.trim() || undefined,
            ack_cross_chain_quarantine: ackCrossChain || undefined,
          },
        }),
      ),
    onSuccess: (batch) => {
      toast.push(`${formatStatus(batch.status)} (${batch.item_count} ${t.colTransfers})`, "ok");
      setOfflinePlan(null);
      setConfirmTxHash("");
      setConfirmNote("");
      setConfirmAckCrossChain(false);
      setStandaloneConfirmOpen(false);
      setStandaloneTxHash("");
      setStandaloneNote("");
      setStandaloneAckCrossChain(false);
      refreshAll();
    },
    onError: (e) => toast.push(extractErrorMessage(e), "danger"),
  });

  const recheckMut = useMutation({
    mutationFn: async (id: string) =>
      unwrap(
        await adminApi.POST("/admin/v1/sweeps/batches/{id}/recheck", {
          params: { path: { id } },
        }),
      ),
    onSuccess: (b) => {
      toast.push(`${t.recheckReceipt}: ${formatStatus(b.status)}`, "ok");
      refreshAll();
    },
    onError: (e) => toast.push(extractErrorMessage(e), "danger"),
  });

  const resolveMut = useMutation({
    mutationFn: async () => {
      if (!resolveBatch) return;
      return unwrap(
        await adminApi.POST("/admin/v1/sweeps/batches/{id}/resolve", {
          params: { path: { id: resolveBatch.id } },
          body: {
            replacement_tx_hash: resolveTxHash.trim(),
            note: resolveNote.trim(),
            ack_cross_chain_quarantine: resolveAckCrossChain || undefined,
          },
        }),
      );
    },
    onSuccess: () => {
      toast.push(t.resolveBatch, "ok");
      setResolveBatch(null);
      setResolveTxHash("");
      setResolveNote("");
      setResolveAckCrossChain(false);
      refreshAll();
    },
    onError: (e) => toast.push(extractErrorMessage(e), "danger"),
  });

  const savePolicyMut = useMutation({
    mutationFn: async () => {
      const micro = usdToMicro(thresholdUsd);
      if (micro < 0) throw new Error("Invalid USD threshold");
      return unwrap(
        await adminApi.PATCH("/admin/v1/settings", {
          body: { auto_sweep_enabled: autoEnabled, sweep_threshold_micro_usd: micro },
        }),
      );
    },
    onSuccess: () => {
      toast.push(t.policySaved, "ok");
      setPolicyOpen(false);
      qc.invalidateQueries({ queryKey: ["admin-settings"] });
      qc.invalidateQueries({ queryKey: ["admin-overview"] });
    },
    onError: (e) => toast.push(extractErrorMessage(e), "danger"),
  });

  function downloadSafeJson(plan: OfflineBatchPlan) {
    downloadTextFile(
      `payhex-safe-${plan.chain_code}-${plan.token_symbol.toLowerCase()}.json`,
      JSON.stringify(plan.safe_tx_builder, null, 2),
    );
  }

  const summary = summaryQ.data;
  const groups = summary?.groups ?? [];

  const failed = [history ? batchesQ : summaryQ, appsQ, settingsQ].find((q) => q.isError);
  if (failed) return <QueryFailure query={failed} />;

  return (
    <div className="space-y-6">
      {/* Header */}
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h1 className="text-xl font-semibold tracking-tight text-[var(--ph-ink)]">{t.treasuryTitle}</h1>
          <p className="mt-0.5 text-[13px] text-[var(--ph-ink-muted)]">{t.treasurySub}</p>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          <Button variant="secondary" size="sm" onClick={() => setStandaloneConfirmOpen(true)}>
            <CheckCircle2 className="h-3.5 w-3.5" />
            <span>{t.confirmOfflineShort}</span>
          </Button>
          <Button variant="secondary" size="sm" onClick={() => setPolicyOpen(true)}>
            <SlidersHorizontal className="h-3.5 w-3.5" />
            <span>{t.sweepPolicy}</span>
          </Button>
        </div>
      </div>

      <Tabs<"pool" | "history">
        value={history ? "history" : "pool"}
        onChange={(next) => navigate("/treasury/" + next)}
        items={[
          { value: "pool", label: t.tabPool },
          { value: "history", label: t.tabHistory },
        ]}
      />
      {!history ? (
        <>
          <div className="grid grid-cols-1 gap-4 lg:grid-cols-3">
            <Card className="p-4 lg:col-span-2">
              <div className="flex items-start gap-3">
                <div className="flex h-9 w-9 shrink-0 items-center justify-center rounded-lg border border-[var(--ph-border)] bg-[var(--ph-surface-muted)]">
                  <Shield className="h-4 w-4 text-[var(--ph-ink)]" />
                </div>
                <div className="min-w-0 flex-1">
                  <div className="flex flex-wrap items-center gap-2">
                    <span className="text-[13px] font-semibold text-[var(--ph-ink)]">
                      {summary?.auto_sweep_configured ? t.modeAutoTitle : t.modeOfflineTitle}
                    </span>
                    {summary?.auto_sweep_configured ? (
                      <Badge tone="ok" dot>
                        {t.modeAutoBadge}
                      </Badge>
                    ) : (
                      <Badge tone="info" dot>
                        {t.modeOfflineBadge}
                      </Badge>
                    )}
                  </div>
                  <p className="mt-1 text-xs leading-relaxed text-[var(--ph-ink-muted)]">
                    {summary?.auto_sweep_configured ? t.modeAutoSub : t.modeOfflineSub}
                  </p>
                  {summary?.executor_address && (
                    <div className="mt-2 flex items-center gap-2 text-xs text-[var(--ph-ink-muted)]">
                      <span>{t.executorLabel}:</span>
                      <AddressPill value={summary.executor_address} head={10} tail={8} />
                    </div>
                  )}
                </div>
              </div>
            </Card>

            <Card className="p-4">
              <div className="text-xs font-medium text-[var(--ph-ink-muted)]">{t.kpiQuarantined}</div>
              <div className="mt-1.5">
                <MoneyAmount
                  micro={summary?.quarantined_unswept_micro_usd ?? 0}
                  className="text-xl font-semibold text-[var(--ph-ink)]"
                />
              </div>
              <p className="mt-1.5 text-[11px] leading-relaxed text-[var(--ph-ink-muted)]">{t.excluded}</p>
            </Card>
          </div>

          {exportContinuation && (
            <div
              role="alert"
              className="flex flex-wrap items-center justify-between gap-3 rounded-xl border border-[#fedf89] bg-[var(--ph-warn-bg)] px-4 py-3 text-xs text-[var(--ph-warn-ink)]"
            >
              <div className="min-w-0 flex-1">
                <div className="font-semibold">
                  {t.exportMismatchBanner}
                  {exportContinuation.skippedCount ? ` (${exportContinuation.skippedCount})` : ""}
                </div>
                <p className="mt-0.5 break-words opacity-90">{exportContinuation.message}</p>
              </div>
              <div className="flex shrink-0 items-center gap-2">
                <Button
                  size="xs"
                  variant="secondary"
                  disabled={exportMut.isPending}
                  onClick={() =>
                    exportMut.mutate({
                      ...exportContinuation.group,
                      after: exportContinuation.nextReceiver,
                    })
                  }
                >
                  {t.continueExport}
                </Button>
                <Button size="xs" variant="ghost" onClick={() => setExportContinuation(null)}>
                  {t.close}
                </Button>
              </div>
            </div>
          )}

          {/* Clean Sweepable Pool */}
          <Card className="overflow-hidden">
            <div className="border-b border-[var(--ph-border)] px-5 py-3.5">
              <h2 className="text-sm font-semibold text-[var(--ph-ink)]">{t.cleanPoolTitle}</h2>
              <p className="mt-0.5 text-xs text-[var(--ph-ink-muted)]">{t.cleanPoolSub}</p>
            </div>
            {groups.length === 0 && !summaryQ.isLoading ? (
              <EmptyState icon={<Wallet className="h-5 w-5" />} title={t.noCleanPool} description={t.noCleanPoolSub} />
            ) : (
              <div className="overflow-x-auto">
                <table className="grouped-table w-full border-collapse text-left text-[13px]">
                  <thead>
                    <tr className="border-b border-[var(--ph-border)] bg-[var(--ph-surface-muted)] text-[11px] font-medium uppercase tracking-wide text-[var(--ph-ink-muted)]">
                      <th className="px-5 py-2.5">{t.colApp}</th>
                      <th className="px-4 py-2.5">{t.colAsset}</th>
                      <th className="px-4 py-2.5 text-right">{t.colReceivers}</th>
                      <th className="px-4 py-2.5 text-right">{t.colTransfers}</th>
                      <th className="px-4 py-2.5 text-right">{t.colAmount}</th>
                      <th className="px-5 py-2.5 text-right">{t.actions}</th>
                    </tr>
                  </thead>
                  <tbody className="divide-y divide-[var(--ph-border)]">
                    {groups.map((g) => (
                      <tr
                        key={`${g.app_id}-${g.chain_code}-${g.token_symbol}`}
                        className="hover:bg-[var(--ph-surface-muted)]/60"
                      >
                        <td data-label={t.colApp} className="px-5 py-3 text-xs font-medium text-[var(--ph-ink)]">
                          {appNameMap[g.app_id] ?? shortHash(g.app_id)}
                          {g.includes_recovery && (
                            <div>
                              <Badge tone="warn">{t.includesRecovery}</Badge>
                            </div>
                          )}
                        </td>
                        <td data-label={t.colAsset} className="px-4 py-3 whitespace-nowrap">
                          <div className="inline-flex items-center gap-1.5">
                            <ChainIcon chain={g.chain_code} className="h-4 w-4" />
                            <TokenIcon symbol={g.token_symbol} className="h-3.5 w-3.5" />
                            <span className="text-xs font-medium">{g.token_symbol}</span>
                          </div>
                        </td>
                        <td data-label={t.colReceivers} className="px-4 py-3 text-right font-mono-num text-xs">
                          {g.receiver_count}
                        </td>
                        <td data-label={t.colTransfers} className="px-4 py-3 text-right font-mono-num text-xs">
                          {g.transfer_count}
                        </td>
                        <td data-label={t.colAmount} className="px-4 py-3 text-right">
                          <MoneyAmount micro={g.total_micro_usd} className="text-[13px] font-semibold" />
                        </td>
                        <td data-label={t.actions} className="px-5 py-3 text-right">
                          <Button
                            variant="secondary"
                            size="xs"
                            disabled={exportMut.isPending}
                            onClick={() => exportMut.mutate(g)}
                          >
                            <Download className="h-3 w-3" />
                            <span>{t.exportSafeBatch}</span>
                          </Button>
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            )}
          </Card>
        </>
      ) : (
        <>
          <Workbench view={view} kind="treasury">
            <Card className="overflow-hidden">
              <div className="flex flex-wrap items-center justify-between gap-2 border-b border-[var(--ph-border)] px-5 py-3.5">
                <h2 className="text-sm font-semibold text-[var(--ph-ink)]">{t.sweepBatchesTitle}</h2>
                <select
                  value={batchStatusFilter}
                  onChange={(e) => setBatchStatusFilter(e.target.value)}
                  className="h-8 rounded-lg border border-[var(--ph-border)] bg-white px-2.5 text-xs outline-none focus:border-[var(--ph-primary)]"
                >
                  <option value="">
                    {t.status}: {t.all}
                  </option>
                  <option value="needs_attention">{t.st_needs_attention}</option>
                  <option value="pending">{t.st_pending}</option>
                  <option value="confirmed">{t.st_confirmed}</option>
                  <option value="voided">{t.st_voided}</option>
                </select>
              </div>
              {batches.length === 0 && !batchesQ.isLoading ? (
                <EmptyState title={t.noData} />
              ) : (
                <div className="overflow-x-auto">
                  <table className="w-full border-collapse text-left text-[13px]">
                    <thead>
                      <tr className="border-b border-[var(--ph-border)] bg-[var(--ph-surface-muted)] text-[11px] font-medium uppercase tracking-wide text-[var(--ph-ink-muted)]">
                        <th className="px-5 py-2.5">{t.colTime}</th>
                        <th className="px-4 py-2.5">{t.colAsset}</th>
                        <th className="px-4 py-2.5">{t.colMode}</th>
                        <th className="px-4 py-2.5">{t.colTxHash}</th>
                        <th className="px-4 py-2.5 text-right">{t.colAmount}</th>
                        <th className="px-4 py-2.5">{t.status}</th>
                        <th className="px-5 py-2.5 text-right">{t.actions}</th>
                      </tr>
                    </thead>
                    <tbody className="divide-y divide-[var(--ph-border)]">
                      {batches.map((b) => (
                        <tr
                          key={b.id}
                          {...view.row(b.id)}
                          className="cursor-pointer hover:bg-[var(--ph-surface-muted)]/60"
                        >
                          <td
                            data-field="date"
                            className="px-5 py-2.5 font-mono-num text-xs text-[var(--ph-ink-muted)] whitespace-nowrap"
                          >
                            {formatTimestamp(b.created_at, locale)}
                          </td>
                          <td data-field="primary" className="px-4 py-2.5 whitespace-nowrap">
                            <div className="inline-flex items-center gap-1.5">
                              <ChainIcon chain={b.chain_code} className="h-4 w-4" />
                              <span className="text-xs font-medium">{b.token_symbol}</span>
                              <span className="font-mono-num text-[11px] text-[var(--ph-ink-muted)]">
                                ({b.item_count})
                              </span>
                            </div>
                          </td>
                          <td data-field="extra" className="px-4 py-2.5">
                            <Badge tone="neutral">
                              {b.mode === "auto" ? t.modeAuto : b.mode === "offline" ? t.modeOffline : b.mode}
                            </Badge>
                          </td>
                          <td data-field="extra" className="px-4 py-2.5">
                            <AddressPill value={b.tx_hash} explorerUrl={explorerTxUrl(b.chain_code, b.tx_hash)} />
                          </td>
                          <td data-field="value" className="px-4 py-2.5 text-right">
                            <MoneyAmount micro={b.total_micro_usd} className="text-xs font-medium" />
                          </td>
                          <td data-field="status" className="px-4 py-2.5">
                            <div className="inline-flex items-center gap-1.5">
                              <StatusBadge status={b.status} />
                              {b.status === "pending" && b.needs_attention && (
                                <Badge tone="danger" dot>
                                  {t.st_needs_attention}
                                </Badge>
                              )}
                            </div>
                          </td>
                          <td data-field="actions" className="px-5 py-2.5 text-right whitespace-nowrap">
                            {b.status === "pending" && (
                              <div className="inline-flex items-center gap-1.5">
                                <Button
                                  variant="secondary"
                                  size="xs"
                                  disabled={recheckMut.isPending}
                                  onClick={() => recheckMut.mutate(b.id)}
                                >
                                  <RefreshCw className="h-3 w-3" />
                                  <span>{t.recheckReceipt}</span>
                                </Button>
                                <Button
                                  variant={b.needs_attention ? "danger" : "ghost"}
                                  size="xs"
                                  onClick={() => {
                                    setResolveBatch(b);
                                    setResolveTxHash("");
                                    setResolveNote("");
                                    setResolveAckCrossChain(false);
                                  }}
                                >
                                  <Wrench className="h-3 w-3" />
                                  <span>{t.verifyReplacement}</span>
                                </Button>
                              </div>
                            )}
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
              busy={batchesQ.isLoading || restored.isLoading}
              query={restored}
              open={Boolean(selectedBatch)}
              onOpenChange={(o) => !o && view.select("")}
              title={selectedBatch ? `${t.sweepBatchPrefix} ${selectedBatch.token_symbol}` : ""}
              subtitle={selectedBatch ? <span className="font-mono-num">{selectedBatch.id}</span> : undefined}
            >
              {selectedBatch && (
                <div className="space-y-4 text-xs">
                  <div className="flex items-center justify-between rounded-xl border border-[var(--ph-border)] bg-[var(--ph-surface-muted)] p-3.5">
                    <MoneyAmount
                      micro={selectedBatch.total_micro_usd}
                      suffix={selectedBatch.token_symbol}
                      className="text-xl font-semibold"
                    />
                    <div className="inline-flex items-center gap-1.5">
                      <StatusBadge status={selectedBatch.status} />
                      {selectedBatch.void_reason && (
                        <Badge tone="neutral">
                          {selectedBatch.void_reason === "superseded" ? t.st_superseded : t.st_reverted}
                        </Badge>
                      )}
                      {selectedBatch.status === "pending" && selectedBatch.needs_attention && (
                        <Badge tone="danger" dot>
                          {t.st_needs_attention}
                        </Badge>
                      )}
                    </div>
                  </div>
                  <div className="space-y-2 rounded-xl border border-[var(--ph-border)] p-3.5">
                    <div className="flex justify-between">
                      <span className="text-[var(--ph-ink-muted)]">{t.colTxHash}</span>
                      <AddressPill
                        value={selectedBatch.tx_hash}
                        explorerUrl={explorerTxUrl(selectedBatch.chain_code, selectedBatch.tx_hash)}
                      />
                    </div>
                    <div className="flex justify-between">
                      <span className="text-[var(--ph-ink-muted)]">{t.colVault}</span>
                      <AddressPill
                        value={selectedBatch.vault_address}
                        explorerUrl={explorerAddrUrl(selectedBatch.chain_code, selectedBatch.vault_address)}
                      />
                    </div>
                    {selectedBatch.original_tx_hash && (
                      <div className="flex items-center justify-between gap-2">
                        <span>{t.originalHash}</span>
                        <AddressPill
                          value={selectedBatch.original_tx_hash}
                          explorerUrl={explorerTxUrl(selectedBatch.chain_code, selectedBatch.original_tx_hash)}
                        />
                      </div>
                    )}
                    {selectedBatch.block_hash && (
                      <div className="flex items-center justify-between gap-2">
                        <span>#{selectedBatch.block_number}</span>
                        <AddressPill value={selectedBatch.block_hash} />
                      </div>
                    )}
                    {selectedBatch.nonce !== undefined && (
                      <div className="flex justify-between">
                        <span className="text-[var(--ph-ink-muted)]">{t.nonceLabel}</span>
                        <span className="font-mono-num">{selectedBatch.nonce}</span>
                      </div>
                    )}
                    <div className="flex justify-between">
                      <span className="text-[var(--ph-ink-muted)]">{t.colTransfers}</span>
                      <span className="font-mono-num">{selectedBatch.item_count}</span>
                    </div>
                  </div>
                  {evidenceQ.isError && (
                    <div
                      role="alert"
                      className="rounded-xl border border-[#fecdca] bg-[var(--ph-danger-bg)] p-3 text-[var(--ph-danger-ink)]"
                    >
                      {extractErrorMessage(evidenceQ.error)}
                    </div>
                  )}
                  {evidenceQ.isFetching && <p className="text-[var(--ph-ink-muted)]">{t.loading}</p>}
                  {evidenceQ.data && (
                    <>
                      {evidenceQ.data.status === "pending" && (
                        <div className="rounded-xl border border-[#b2ddff] bg-[var(--ph-info-bg)] p-3 text-[var(--ph-info-ink)]">
                          <span>{t.evidencePending}</span>
                          {(evidenceQ.data.confirmations ?? 0) > 0 && (
                            <span className="ml-1.5 font-mono-num font-semibold">
                              ({evidenceQ.data.confirmations} {t.confirmationsCount})
                            </span>
                          )}
                        </div>
                      )}
                      {evidenceQ.data.status === "reverted" && (
                        <div
                          role="alert"
                          className="rounded-xl border border-[#fecdca] bg-[var(--ph-danger-bg)] p-3 text-[var(--ph-danger-ink)]"
                        >
                          {t.evidenceReverted}
                        </div>
                      )}
                      {evidenceQ.data.status === "unavailable" && (
                        <div
                          role="alert"
                          className="rounded-xl border border-[#fedf89] bg-[var(--ph-warn-bg)] p-3 text-[var(--ph-warn-ink)]"
                        >
                          <div className="font-medium">{t.evidenceUnavailable}</div>
                          {evidenceQ.data.error && (
                            <div className="mt-1 break-words font-mono-num text-[11px]">{evidenceQ.data.error}</div>
                          )}
                        </div>
                      )}
                      {(evidenceQ.data.data ?? []).map((row) => (
                        <div key={row.address} className="space-y-2 border-t border-[var(--ph-border)] pt-3">
                          <AddressPill
                            value={row.address}
                            explorerUrl={explorerAddrUrl(selectedBatch.chain_code, row.address)}
                          />
                          <dl className="grid grid-cols-2 gap-3">
                            <div>
                              <dt className="text-[var(--ph-ink-muted)]">{t.expectedRaw}</dt>
                              <dd className="break-all font-mono-num">{row.expected_raw}</dd>
                            </div>
                            <div>
                              <dt className="text-[var(--ph-ink-muted)]">{t.observedRaw}</dt>
                              <dd
                                className={
                                  row.observed_raw?.join() === row.expected_raw
                                    ? "break-all font-mono-num"
                                    : "break-all font-mono-num text-[var(--ph-danger-ink)]"
                                }
                              >
                                {row.observed_raw?.join(" + ") || "—"}
                              </dd>
                            </div>
                          </dl>
                        </div>
                      ))}
                    </>
                  )}
                  {selectedBatch.error_summary && (
                    <div className="rounded-xl border border-[#fecdca] bg-[var(--ph-danger-bg)] p-3 font-mono-num text-[11px] text-[var(--ph-danger-ink)]">
                      {selectedBatch.error_summary}
                    </div>
                  )}
                </div>
              )}
            </Inspector>
          </Workbench>
        </>
      )}
      <Drawer
        open={policyOpen}
        onOpenChange={setPolicyOpen}
        title={t.sweepPolicy}
        subtitle={t.treasurySub}
        footer={
          <div className="flex justify-end gap-2">
            <Button variant="secondary" size="sm" onClick={() => setPolicyOpen(false)}>
              {t.cancel}
            </Button>
            <Button size="sm" onClick={() => savePolicyMut.mutate()} disabled={savePolicyMut.isPending}>
              {savePolicyMut.isPending ? t.saving : t.save}
            </Button>
          </div>
        }
      >
        <div className="space-y-4 text-xs">
          <div className="flex items-center justify-between rounded-xl border border-[var(--ph-border)] p-3.5">
            <span className="font-medium text-[var(--ph-ink)]">{t.policyAutoEnable}</span>
            <Switch checked={autoEnabled} onCheckedChange={setAutoEnabled} />
          </div>
          <div>
            <label className="mb-1.5 block font-medium text-[var(--ph-ink-secondary)]">{t.policyThreshold}</label>
            <input
              value={thresholdUsd}
              onChange={(e) => setThresholdUsd(e.target.value)}
              className="w-full rounded-lg border border-[var(--ph-border)] px-3 py-2 font-mono-num text-sm outline-none focus:border-[var(--ph-primary)]"
            />
          </div>
        </div>
      </Drawer>

      {/* Offline / Safe Execution Drawer */}
      <Drawer
        open={Boolean(offlinePlan)}
        onOpenChange={(o) => !o && setOfflinePlan(null)}
        title={t.offlineDrawerTitle}
        subtitle={
          offlinePlan
            ? `${offlinePlan.chain_code.toUpperCase()} · ${offlinePlan.token_symbol} · ${offlinePlan.receiver_count} ${t.colReceivers} · ${offlinePlan.transfer_count} ${t.colTransfers}`
            : undefined
        }
      >
        {offlinePlan && (
          <div className="space-y-4 text-xs">
            {offlinePlan.includes_recovery && <Badge tone="warn">{t.includesRecovery}</Badge>}
            {Boolean(offlinePlan.skipped?.length) && (
              <details className="rounded-lg border border-[var(--ph-border)] p-3">
                <summary className="cursor-pointer">
                  {t.balanceMismatch} ({offlinePlan.skipped?.length})
                </summary>
                <div className="mt-2 max-h-44 space-y-1 overflow-y-auto">
                  {offlinePlan.skipped?.map((row) => (
                    <div key={row.address} className="break-all">
                      <AddressPill value={row.address} /> {row.expected_raw} / {row.observed_raw}
                    </div>
                  ))}
                </div>
              </details>
            )}
            {offlinePlan.next_receiver && (
              <Button
                size="sm"
                variant="secondary"
                disabled={exportMut.isPending}
                onClick={() => exportMut.mutate({ ...offlinePlan, after: offlinePlan.next_receiver })}
              >
                {t.nextReceivers}
              </Button>
            )}
            <div className="rounded-xl border border-[var(--ph-border)] bg-[var(--ph-surface-muted)] p-3.5">
              <div className="text-[11px] text-[var(--ph-ink-muted)]">{t.colAmount}</div>
              <MoneyAmount
                micro={offlinePlan.total_micro_usd}
                suffix={offlinePlan.token_symbol}
                className="mt-0.5 text-xl font-semibold"
              />
              <div className="mt-2 flex items-center justify-between text-[11px] text-[var(--ph-ink-muted)]">
                <span>{t.colVault}</span>
                <AddressPill value={offlinePlan.vault_address} />
              </div>
            </div>

            <div className="flex gap-2">
              <Button size="sm" className="flex-1" onClick={() => downloadSafeJson(offlinePlan)}>
                <Download className="h-3.5 w-3.5" />
                <span>{t.downloadSafeJson}</span>
              </Button>
              <CopyButton value={offlinePlan.call.calldata} label={t.copyCalldata} className="flex-1" />
            </div>

            <form
              onSubmit={(e) => {
                e.preventDefault();
                confirmOfflineMut.mutate({
                  chain: offlinePlan.chain_code,
                  txHash: confirmTxHash,
                  note: confirmNote,
                  ackCrossChain: confirmAckCrossChain,
                });
              }}
              className="space-y-3 rounded-xl border border-[var(--ph-border)] p-3.5"
            >
              <div>
                <div className="font-semibold text-[var(--ph-ink)]">{t.confirmOfflineTitle}</div>
                <p className="mt-0.5 text-[11px] leading-relaxed text-[var(--ph-ink-muted)]">{t.confirmOfflineDesc}</p>
              </div>
              <input
                value={confirmTxHash}
                onChange={(e) => setConfirmTxHash(e.target.value)}
                required
                placeholder="0x..."
                className="w-full rounded-lg border border-[var(--ph-border)] bg-[var(--ph-surface-muted)] px-3 py-2 font-mono-num text-xs outline-none focus:border-[var(--ph-primary)] focus:bg-white"
              />
              <label className="flex cursor-pointer items-start gap-2 rounded-lg border border-[var(--ph-border)] bg-[var(--ph-surface-muted)]/60 p-2.5">
                <input
                  type="checkbox"
                  className="mt-0.5"
                  checked={confirmAckCrossChain}
                  onChange={(e) => setConfirmAckCrossChain(e.target.checked)}
                />
                <span>
                  <span className="block font-medium text-[var(--ph-ink)]">{t.ackCrossChainLabel}</span>
                  <span className="block text-[11px] text-[var(--ph-ink-muted)]">{t.ackCrossChainDesc}</span>
                </span>
              </label>
              {confirmAckCrossChain && (
                <input
                  value={confirmNote}
                  onChange={(e) => setConfirmNote(e.target.value)}
                  required
                  placeholder={t.noteRequired}
                  className="w-full rounded-lg border border-[var(--ph-border)] px-3 py-2 text-xs outline-none focus:border-[var(--ph-primary)]"
                />
              )}
              <Button
                type="submit"
                size="sm"
                className="w-full"
                disabled={confirmOfflineMut.isPending || (confirmAckCrossChain && !confirmNote.trim())}
              >
                {t.confirmOfflineBtn}
              </Button>
            </form>
          </div>
        )}
      </Drawer>

      {/* Standalone Confirm Offline Tx Modal */}
      <Modal
        open={standaloneConfirmOpen}
        onOpenChange={setStandaloneConfirmOpen}
        title={t.confirmOfflineTitle}
        description={t.confirmOfflineDesc}
        size="sm"
      >
        <form
          onSubmit={(e) => {
            e.preventDefault();
            confirmOfflineMut.mutate({
              chain: standaloneChain,
              txHash: standaloneTxHash,
              note: standaloneNote,
              ackCrossChain: standaloneAckCrossChain,
            });
          }}
          className="space-y-3.5 text-xs"
        >
          <div>
            <label className="mb-1 block font-medium text-[var(--ph-ink-secondary)]">{t.colChain}</label>
            <select
              value={standaloneChain}
              onChange={(e) => setStandaloneChain(e.target.value)}
              className="w-full rounded-lg border border-[var(--ph-border)] bg-white px-3 py-2 text-xs outline-none focus:border-[var(--ph-primary)]"
            >
              <option value="bsc">BSC</option>
              <option value="arbitrum">Arbitrum</option>
              <option value="base">Base</option>
              <option value="polygon">Polygon</option>
            </select>
          </div>
          <div>
            <label className="mb-1 block font-medium text-[var(--ph-ink-secondary)]">{t.colTxHash}</label>
            <input
              value={standaloneTxHash}
              onChange={(e) => setStandaloneTxHash(e.target.value)}
              required
              placeholder="0x..."
              className="w-full rounded-lg border border-[var(--ph-border)] px-3 py-2 font-mono-num text-xs outline-none focus:border-[var(--ph-primary)]"
            />
          </div>
          <label className="flex cursor-pointer items-start gap-2 rounded-lg border border-[var(--ph-border)] bg-[var(--ph-surface-muted)]/60 p-2.5">
            <input
              type="checkbox"
              className="mt-0.5"
              checked={standaloneAckCrossChain}
              onChange={(e) => setStandaloneAckCrossChain(e.target.checked)}
            />
            <span>
              <span className="block font-medium text-[var(--ph-ink)]">{t.ackCrossChainLabel}</span>
              <span className="block text-[11px] text-[var(--ph-ink-muted)]">{t.ackCrossChainDesc}</span>
            </span>
          </label>
          {standaloneAckCrossChain && (
            <div>
              <label className="mb-1 block font-medium text-[var(--ph-ink-secondary)]">{t.note}</label>
              <input
                value={standaloneNote}
                onChange={(e) => setStandaloneNote(e.target.value)}
                required
                className="w-full rounded-lg border border-[var(--ph-border)] px-3 py-2 text-xs outline-none focus:border-[var(--ph-primary)]"
              />
            </div>
          )}
          <div className="flex justify-end gap-2">
            <Button type="button" variant="secondary" size="sm" onClick={() => setStandaloneConfirmOpen(false)}>
              {t.cancel}
            </Button>
            <Button
              type="submit"
              size="sm"
              disabled={confirmOfflineMut.isPending || (standaloneAckCrossChain && !standaloneNote.trim())}
            >
              {t.confirmOfflineBtn}
            </Button>
          </div>
        </form>
      </Modal>

      {/* Batch Detail Drawer */}

      {/* Resolve Pending Batch Modal */}
      <Modal
        open={Boolean(resolveBatch)}
        onOpenChange={(o) => !o && setResolveBatch(null)}
        title={t.resolveTitle}
        size="sm"
      >
        <form
          onSubmit={(e) => {
            e.preventDefault();
            resolveMut.mutate();
          }}
          className="space-y-3.5"
        >
          <p className="text-xs text-[var(--ph-ink-muted)]">{t.replacementPolicy}</p>
          <div>
            <label className="mb-1 block text-xs font-medium text-[var(--ph-ink-secondary)]">
              {t.resolveReplacementHash}
            </label>
            <input
              value={resolveTxHash}
              onChange={(e) => setResolveTxHash(e.target.value)}
              required
              placeholder="0x..."
              className="w-full rounded-lg border border-[var(--ph-border)] px-3 py-2 font-mono-num text-xs outline-none focus:border-[var(--ph-primary)]"
            />
          </div>
          <div>
            <label className="mb-1 block text-xs font-medium text-[var(--ph-ink-secondary)]">{t.note}</label>
            <input
              value={resolveNote}
              onChange={(e) => setResolveNote(e.target.value)}
              required
              className="w-full rounded-lg border border-[var(--ph-border)] px-3 py-2 text-xs outline-none focus:border-[var(--ph-primary)]"
            />
          </div>
          <label className="flex cursor-pointer items-start gap-2 rounded-lg border border-[var(--ph-border)] bg-[var(--ph-surface-muted)]/60 p-2.5 text-xs">
            <input
              type="checkbox"
              className="mt-0.5"
              checked={resolveAckCrossChain}
              onChange={(e) => setResolveAckCrossChain(e.target.checked)}
            />
            <span>
              <span className="block font-medium text-[var(--ph-ink)]">{t.ackCrossChainLabel}</span>
              <span className="block text-[11px] text-[var(--ph-ink-muted)]">{t.ackCrossChainDesc}</span>
            </span>
          </label>
          <div className="flex justify-end gap-2">
            <Button type="button" variant="secondary" size="sm" onClick={() => setResolveBatch(null)}>
              {t.cancel}
            </Button>
            <Button type="submit" size="sm" disabled={resolveMut.isPending}>
              {t.confirm}
            </Button>
          </div>
        </form>
      </Modal>
    </div>
  );
}
