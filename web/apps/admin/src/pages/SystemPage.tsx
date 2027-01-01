import { useDebouncedFilter, useInspection, Workbench, Inspector } from "../components/Workbench";
import { QueryFailure } from "../components/QueryFailure";
import { useNavigate, useParams } from "react-router";
import React from "react";
import { useInfiniteQuery, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { AlertTriangle, Download, History, RefreshCw, ShieldCheck } from "lucide-react";
import { AddressPill, Badge, Button, Card, ChainIcon, EmptyState, Modal, Switch, Tabs, useToast } from "@payhex/ui";
import { formatTimestamp } from "@payhex/shared";
import {
  adminApi,
  downloadTextFile,
  explorerAddrUrl,
  extractErrorMessage,
  prettyJSON,
  unwrap,
  type AuditLogView,
} from "../lib/client";
import { useAdminI18n } from "../lib/i18n";

function extractAuditNote(detailJson?: string | null): string {
  if (!detailJson) return "";
  try {
    const parsed = JSON.parse(detailJson) as { note?: unknown; reason?: unknown };
    if (typeof parsed.note === "string" && parsed.note.trim()) return parsed.note.trim();
    if (typeof parsed.reason === "string" && parsed.reason.trim()) return parsed.reason.trim();
  } catch {
    // ignore malformed JSON
  }
  return "";
}

export function SystemPage() {
  const { t, locale } = useAdminI18n();
  const toast = useToast();
  const navigate = useNavigate();
  const { tab } = useParams();
  const section = tab === "audit" || tab === "contracts" ? tab : "runtime";
  const qc = useQueryClient();

  const [freezeTarget, setFreezeTarget] = React.useState<boolean | null>(null);
  const [actionInput, setActionInput, actionFilter] = useDebouncedFilter("action");
  const view = useInspection();

  const settingsQ = useQuery({
    enabled: section === "runtime",
    queryKey: ["admin-settings"],
    queryFn: async () => unwrap(await adminApi.GET("/admin/v1/settings")),
  });

  const chainsQ = useQuery({
    enabled: section === "runtime",
    queryKey: ["admin-chains"],
    queryFn: async () => unwrap(await adminApi.GET("/admin/v1/chains")).data ?? [],
  });

  const contractsQ = useQuery({
    enabled: section === "contracts",
    queryKey: ["admin-system-contracts"],
    queryFn: async () => unwrap(await adminApi.GET("/admin/v1/system/contracts")),
    staleTime: 60_000,
  });

  const auditQ = useInfiniteQuery({
    enabled: section === "audit",
    queryKey: ["admin-audit", actionFilter],
    initialPageParam: "",
    queryFn: async ({ pageParam }) =>
      unwrap(
        await adminApi.GET("/admin/v1/audit", {
          params: {
            query: {
              action: actionFilter.trim() || undefined,
              cursor: pageParam || undefined,
              limit: 40,
            },
          },
        }),
      ),
    getNextPageParam: (lastPage) => (lastPage.has_more ? lastPage.next_cursor || undefined : undefined),
  });

  const auditItems = auditQ.data?.pages.flatMap((p) => p.data ?? []) ?? [];
  const inList = auditItems.find((item) => item.id === view.id);
  const restored = useQuery({
    queryKey: ["admin-audit", { record: view.id }],
    enabled: section === "audit" && Boolean(view.id && !inList && auditQ.isSuccess),
    queryFn: async () =>
      unwrap(
        await adminApi.GET("/admin/v1/audit", {
          params: { query: { audit_id: view.id } },
        }),
      ).data?.find((row) => row.id === view.id) ?? null,
  });
  const selectedAudit = inList ?? restored.data;

  const freezeMut = useMutation({
    mutationFn: async (enabled: boolean) =>
      unwrap(
        await adminApi.PATCH("/admin/v1/settings", {
          body: { maintenance_freeze: enabled },
        }),
      ),
    onSuccess: () => {
      toast.push(t.freezeTitle, "ok");
      setFreezeTarget(null);
      qc.invalidateQueries({ queryKey: ["admin-settings"] });
      qc.invalidateQueries({ queryKey: ["admin-overview"] });
      qc.invalidateQueries({ queryKey: ["admin-audit"] });
    },
    onError: (e) => toast.push(extractErrorMessage(e), "danger"),
  });

  const toggleChainMut = useMutation({
    mutationFn: async ({ code, enabled }: { code: string; enabled: boolean }) =>
      unwrap(
        await adminApi.PATCH("/admin/v1/chains/{code}", {
          params: { path: { code } },
          body: { enabled },
        }),
      ),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ["admin-chains"] });
      qc.invalidateQueries({ queryKey: ["admin-overview"] });
      qc.invalidateQueries({ queryKey: ["admin-audit"] });
    },
    onError: (e) => toast.push(extractErrorMessage(e), "danger"),
  });

  const failed = (
    section === "runtime" ? [settingsQ, chainsQ] : section === "contracts" ? [contractsQ] : [auditQ]
  ).find((q) => q.isError);
  const frozen = Boolean(settingsQ.data?.maintenance_freeze);
  const chains = chainsQ.data ?? [];
  const contracts = contractsQ.data;
  const contractChains = contracts?.chains ?? [];

  return (
    <div className="space-y-6">
      <div>
        <h1 className="text-xl font-semibold tracking-tight text-[var(--ph-ink)]">{t.systemTitle}</h1>
        <p className="mt-0.5 text-[13px] text-[var(--ph-ink-muted)]">{t.systemSub}</p>
      </div>

      <Tabs<"runtime" | "contracts" | "audit">
        value={section}
        onChange={(next) => navigate("/system/" + next)}
        items={[
          { value: "runtime", label: t.tabRuntime },
          { value: "contracts", label: t.tabContracts },
          { value: "audit", label: t.tabAudit },
        ]}
      />
      {failed && <QueryFailure query={failed} />}
      {!failed && section === "runtime" && (
        <>
          <Card
            className={`flex flex-wrap items-center justify-between gap-4 p-5 ${
              frozen ? "border-[#fecdca] bg-[var(--ph-danger-bg)]/50" : ""
            }`}
          >
            <div className="flex items-start gap-3">
              <div
                className={`flex h-9 w-9 shrink-0 items-center justify-center rounded-lg border ${
                  frozen
                    ? "border-[#fecdca] bg-[var(--ph-danger-bg)] text-[var(--ph-danger-ink)]"
                    : "border-[var(--ph-border)] bg-[var(--ph-surface-muted)] text-[var(--ph-ink)]"
                }`}
              >
                <AlertTriangle className="h-4 w-4" />
              </div>
              <div>
                <div className="flex items-center gap-2">
                  <span className="text-sm font-semibold text-[var(--ph-ink)]">{t.freezeTitle}</span>
                  {frozen && (
                    <Badge tone="danger" dot>
                      {t.activeFlag}
                    </Badge>
                  )}
                </div>
                <p className="mt-0.5 max-w-2xl text-xs leading-relaxed text-[var(--ph-ink-muted)]">{t.freezeDesc}</p>
              </div>
            </div>
            <Switch
              checked={frozen}
              disabled={settingsQ.isLoading || freezeMut.isPending}
              onCheckedChange={(next) => setFreezeTarget(next)}
              ariaLabel={t.freezeTitle}
            />
          </Card>

          {/* Pinned Networks & Scanner State */}
          <Card className="overflow-hidden">
            <div className="border-b border-[var(--ph-border)] px-5 py-3.5">
              <h2 className="text-sm font-semibold text-[var(--ph-ink)]">{t.contractsTitle}</h2>
              <p className="mt-0.5 text-xs text-[var(--ph-ink-muted)]">{t.contractsSub}</p>
            </div>
            <div className="overflow-x-auto">
              <table className="grouped-table w-full border-collapse text-left text-[13px]">
                <thead>
                  <tr className="border-b border-[var(--ph-border)] bg-[var(--ph-surface-muted)] text-[11px] font-medium uppercase tracking-wide text-[var(--ph-ink-muted)]">
                    <th className="px-5 py-2.5">{t.colChain}</th>
                    <th className="px-4 py-2.5">{t.deployerRegistryCol}</th>
                    <th className="px-4 py-2.5">{t.colQuorum}</th>
                    <th className="px-4 py-2.5 text-right">{t.colBlock}</th>
                    <th className="px-4 py-2.5">{t.colActive}</th>
                    <th className="px-5 py-2.5 text-right">{t.colStatus}</th>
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
                            <div className="font-mono-num text-[11px] text-[var(--ph-ink-muted)]">
                              {ch.min_confirmations} {t.confsSuffix}
                            </div>
                          </div>
                        </div>
                      </td>
                      <td data-label={t.deployerRegistryCol} className="px-4 py-3">
                        <div className="flex flex-col gap-1">
                          <AddressPill
                            value={ch.deployer_address}
                            explorerUrl={explorerAddrUrl(ch.code, ch.deployer_address, ch.explorer_base_url)}
                          />
                          <AddressPill
                            value={ch.registry_address}
                            explorerUrl={explorerAddrUrl(ch.code, ch.registry_address, ch.explorer_base_url)}
                          />
                        </div>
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
                      <td data-label={t.colActive} className="px-4 py-3">
                        <Switch
                          checked={ch.enabled}
                          disabled={toggleChainMut.isPending}
                          onCheckedChange={(v) => toggleChainMut.mutate({ code: ch.code, enabled: v })}
                        />
                      </td>
                      <td data-label={t.colStatus} className="px-5 py-3 text-right">
                        {!ch.enabled ? (
                          <Badge tone="neutral" dot>
                            {t.paused}
                          </Badge>
                        ) : ch.last_scan_error ? (
                          <Badge tone="danger" dot>
                            {ch.last_scan_error.startsWith("RPC_DISAGREEMENT") ||
                            ch.last_scan_error.startsWith("CHAIN_REORG")
                              ? t.halted
                              : t.scanError}
                          </Badge>
                        ) : ch.payable ? (
                          <Badge tone="ok" dot>
                            {t.payable}
                          </Badge>
                        ) : (
                          <Badge tone="warn" dot>
                            {t.unready}
                          </Badge>
                        )}
                        {ch.last_scan_error && (
                          <p className="ml-auto mt-1 max-w-xs break-words text-xs text-[var(--ph-danger-ink)]">
                            {ch.last_scan_error}
                          </p>
                        )}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </Card>
        </>
      )}
      {!failed && section === "contracts" && (
        <Card className="overflow-hidden">
          <div className="flex flex-wrap items-center justify-between gap-3 border-b border-[var(--ph-border)] px-5 py-3.5">
            <div>
              <div className="flex items-center gap-2">
                <ShieldCheck className="h-4 w-4 text-[var(--ph-ink-secondary)]" />
                <h2 className="text-sm font-semibold text-[var(--ph-ink)]">{t.onChainTitle}</h2>
              </div>
              <p className="mt-0.5 text-xs text-[var(--ph-ink-muted)]">{t.onChainSub}</p>
            </div>
            <Button variant="secondary" size="sm" onClick={() => contractsQ.refetch()} disabled={contractsQ.isFetching}>
              <RefreshCw className={`h-3.5 w-3.5 ${contractsQ.isFetching ? "animate-spin" : ""}`} />
              <span>{t.inspectOnChain}</span>
            </Button>
          </div>

          {(contracts?.safe_owner || contracts?.executor_address) && (
            <div className="flex flex-wrap items-center gap-4 border-b border-[var(--ph-border)] bg-[var(--ph-surface-muted)]/50 px-5 py-2.5 text-xs">
              {contracts.safe_owner && (
                <div className="flex items-center gap-2">
                  <span className="text-[var(--ph-ink-muted)]">{t.safeOwnerLabel}:</span>
                  <AddressPill value={contracts.safe_owner} head={8} tail={6} />
                </div>
              )}
              <div className="flex items-center gap-2">
                <span className="text-[var(--ph-ink-muted)]">{t.executorLabel}:</span>
                {contracts.executor_address ? (
                  <AddressPill value={contracts.executor_address} head={8} tail={6} />
                ) : (
                  <Badge tone="info">{t.modeOfflineBadge}</Badge>
                )}
              </div>
            </div>
          )}

          <div className="overflow-x-auto">
            <table className="grouped-table w-full border-collapse text-left text-[13px]">
              <thead>
                <tr className="border-b border-[var(--ph-border)] bg-[var(--ph-surface-muted)] text-[11px] font-medium uppercase tracking-wide text-[var(--ph-ink-muted)]">
                  <th className="px-5 py-2.5">{t.colChain}</th>
                  <th className="px-4 py-2.5">{t.colVault}</th>
                  <th className="px-4 py-2.5">{t.rootOfTrustCol}</th>
                  <th className="px-5 py-2.5 text-right">{t.safeGovCol}</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-[var(--ph-border)]">
                {contractChains.map((ch) => {
                  const severeErr = Boolean(
                    ch.error && (ch.error.includes("RPC_DISAGREEMENT") || ch.error.toLowerCase().includes("mismatch")),
                  );
                  return (
                    <tr key={ch.chain_code} className="hover:bg-[var(--ph-surface-muted)]/60">
                      <td data-label={t.colChain} className="px-5 py-3">
                        <div className="flex items-center gap-2">
                          <ChainIcon chain={ch.chain_code} className="h-5 w-5" />
                          <span className="font-medium text-[var(--ph-ink)]">{ch.display_name}</span>
                        </div>
                      </td>
                      <td data-label={t.colVault} className="px-4 py-3">
                        {ch.on_chain_default_vault ? (
                          <AddressPill
                            value={ch.on_chain_default_vault}
                            explorerUrl={explorerAddrUrl(
                              ch.chain_code,
                              ch.on_chain_default_vault,
                              ch.explorer_base_url,
                            )}
                          />
                        ) : (
                          <span className="text-xs text-[var(--ph-ink-faint)]">—</span>
                        )}
                      </td>
                      <td data-label={t.rootOfTrustCol} className="px-4 py-3">
                        {ch.error ? (
                          <div className="space-y-1">
                            <Badge tone={severeErr ? "danger" : "warn"} dot>
                              {severeErr ? t.halted : t.scanError}
                            </Badge>
                            <p
                              className={`max-w-md break-words text-xs leading-relaxed ${
                                severeErr ? "text-[var(--ph-danger-ink)]" : "text-[var(--ph-warn-ink)]"
                              }`}
                            >
                              {ch.error}
                            </p>
                          </div>
                        ) : (
                          <div className="flex flex-wrap items-center gap-1.5">
                            <Badge tone={ch.owner_matches ? "ok" : "danger"} dot>
                              {ch.owner_matches ? t.ownerMatch : t.ownerMismatch}
                            </Badge>
                            <Badge tone={ch.implementation_matches ? "ok" : "danger"} dot>
                              {ch.implementation_matches ? t.implementationOk : t.implementationMismatch}
                            </Badge>
                            <Badge tone={ch.all_tokens_whitelisted ? "ok" : "warn"} dot>
                              {ch.all_tokens_whitelisted ? t.tokensOk : t.tokensPending}
                            </Badge>
                            {contracts?.executor_address && (
                              <Badge tone={ch.executor_authorized ? "ok" : "danger"} dot>
                                {ch.executor_authorized ? t.executorOk : t.executorUnauthorized}
                              </Badge>
                            )}
                            {ch.paused && (
                              <Badge tone="danger" dot>
                                {t.st_paused}
                              </Badge>
                            )}
                          </div>
                        )}
                      </td>
                      <td data-label={t.safeGovCol} className="px-5 py-3 text-right">
                        {ch.safe_governance_json ? (
                          <Button
                            variant="secondary"
                            size="xs"
                            onClick={() =>
                              downloadTextFile(`payhex-safe-governance-${ch.chain_code}.json`, ch.safe_governance_json!)
                            }
                          >
                            <Download className="h-3 w-3" />
                            <span>{t.downloadSafeGov}</span>
                          </Button>
                        ) : (
                          <span className="text-xs text-[var(--ph-ink-faint)]">—</span>
                        )}
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
        </Card>
      )}
      {!failed && section === "audit" && (
        <Workbench view={view} kind="system">
          <Card className="overflow-hidden">
            <div className="flex flex-wrap items-center justify-between gap-3 border-b border-[var(--ph-border)] px-5 py-3.5">
              <div>
                <h2 className="text-sm font-semibold text-[var(--ph-ink)]">{t.auditLogTitle}</h2>
                <p className="mt-0.5 text-xs text-[var(--ph-ink-muted)]">{t.auditLogSub}</p>
              </div>
              <input
                value={actionInput}
                onChange={(e) => setActionInput(e.target.value)}
                placeholder={t.filterActionPlaceholder}
                className="h-8 w-56 rounded-lg border border-[var(--ph-border)] bg-white px-2.5 text-xs outline-none focus:border-[var(--ph-primary)]"
              />
            </div>
            {auditItems.length === 0 && !auditQ.isLoading ? (
              <EmptyState icon={<History className="h-5 w-5" />} title={t.noData} />
            ) : (
              <div className="overflow-x-auto">
                <table className="w-full border-collapse text-left text-[13px]">
                  <thead>
                    <tr className="border-b border-[var(--ph-border)] bg-[var(--ph-surface-muted)] text-[11px] font-medium uppercase tracking-wide text-[var(--ph-ink-muted)]">
                      <th className="px-5 py-2.5">{t.colTime}</th>
                      <th className="px-4 py-2.5">{t.colActor}</th>
                      <th className="px-4 py-2.5">{t.colAction}</th>
                      <th className="px-4 py-2.5">{t.colEntity}</th>
                      <th className="px-5 py-2.5 text-right">{t.colIp}</th>
                    </tr>
                  </thead>
                  <tbody className="divide-y divide-[var(--ph-border)]">
                    {auditItems.map((row) => (
                      <tr
                        key={row.id}
                        {...view.row(row.id)}
                        className="cursor-pointer hover:bg-[var(--ph-surface-muted)]/70"
                      >
                        <td
                          data-field="date"
                          className="px-5 py-2.5 font-mono-num text-xs text-[var(--ph-ink-muted)] whitespace-nowrap"
                        >
                          {formatTimestamp(row.created_at, locale)}
                        </td>
                        <td data-field="sub" className="px-4 py-2.5 text-xs text-[var(--ph-ink)]">
                          {row.actor}
                        </td>
                        <td data-field="primary" className="px-4 py-2.5">
                          <Badge tone="neutral" className="font-mono-num">
                            {row.action}
                          </Badge>
                        </td>
                        <td
                          data-field="value"
                          className="px-4 py-2.5 font-mono-num text-xs text-[var(--ph-ink-secondary)]"
                        >
                          {row.entity_type} · {row.entity_id}
                        </td>
                        <td
                          data-field="extra"
                          className="px-5 py-2.5 text-right font-mono-num text-xs text-[var(--ph-ink-muted)]"
                        >
                          {row.client_ip || "—"}
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            )}
            {auditQ.hasNextPage && (
              <div className="border-t border-[var(--ph-border)] px-4 py-2.5 text-center">
                <Button
                  variant="ghost"
                  size="sm"
                  onClick={() => auditQ.fetchNextPage()}
                  disabled={auditQ.isFetchingNextPage}
                >
                  {t.loadMore}
                </Button>
              </div>
            )}
          </Card>
          <Inspector
            recordId={view.id}
            busy={auditQ.isLoading || restored.isLoading}
            query={restored}
            scoped={false}
            open={Boolean(selectedAudit)}
            onOpenChange={(o) => !o && view.select("")}
            title={selectedAudit?.action ?? t.auditDetailTitle}
            subtitle={
              selectedAudit ? (
                <span className="font-mono-num">
                  {selectedAudit.actor} · {formatTimestamp(selectedAudit.created_at, locale)}
                </span>
              ) : undefined
            }
          >
            {selectedAudit && (
              <div className="space-y-4 text-xs">
                <div className="space-y-2 rounded-xl border border-[var(--ph-border)] p-3.5">
                  <div className="flex justify-between gap-2">
                    <span className="text-[var(--ph-ink-muted)]">{t.colActor}</span>
                    <span className="font-medium text-[var(--ph-ink)]">{selectedAudit.actor}</span>
                  </div>
                  <div className="flex justify-between gap-2">
                    <span className="text-[var(--ph-ink-muted)]">{t.colTime}</span>
                    <span className="font-mono-num">{formatTimestamp(selectedAudit.created_at, locale)}</span>
                  </div>
                  <div className="flex justify-between gap-2">
                    <span className="text-[var(--ph-ink-muted)]">{t.colIp}</span>
                    <span className="font-mono-num">{selectedAudit.client_ip || "—"}</span>
                  </div>
                  <div className="flex justify-between gap-2">
                    <span className="text-[var(--ph-ink-muted)]">{t.colEntity}</span>
                    <span className="font-mono-num break-all text-right">
                      {selectedAudit.entity_type} · {selectedAudit.entity_id}
                    </span>
                  </div>
                  {extractAuditNote(selectedAudit.detail_json) && (
                    <div className="flex justify-between gap-3 border-t border-[var(--ph-border)] pt-2">
                      <span className="shrink-0 text-[var(--ph-ink-muted)]">{t.note}</span>
                      <span className="break-words text-right text-[var(--ph-ink)]">
                        {extractAuditNote(selectedAudit.detail_json)}
                      </span>
                    </div>
                  )}
                </div>
                <div>
                  <div className="mb-1.5 text-[11px] font-semibold uppercase tracking-wide text-[var(--ph-ink-muted)]">
                    {t.auditPayloadLabel}
                  </div>
                  <pre className="max-h-96 overflow-auto rounded-xl border border-[var(--ph-border)] bg-[var(--ph-surface-muted)] p-3 font-mono-num text-[11px]">
                    {prettyJSON(selectedAudit.detail_json)}
                  </pre>
                </div>
              </div>
            )}
          </Inspector>
        </Workbench>
      )}
      <Modal
        open={freezeTarget !== null}
        onOpenChange={(o) => !o && setFreezeTarget(null)}
        title={t.freezeTitle}
        size="sm"
      >
        <div className="space-y-4 text-xs">
          <p className="leading-relaxed text-[var(--ph-ink-secondary)]">
            {freezeTarget ? t.freezeConfirmEnable : t.freezeConfirmDisable}
          </p>
          <div className="flex justify-end gap-2">
            <Button variant="secondary" size="sm" onClick={() => setFreezeTarget(null)}>
              {t.cancel}
            </Button>
            <Button
              variant={freezeTarget ? "danger-solid" : "primary"}
              size="sm"
              disabled={freezeMut.isPending}
              onClick={() => freezeTarget !== null && freezeMut.mutate(freezeTarget)}
            >
              {t.confirm}
            </Button>
          </div>
        </div>
      </Modal>
    </div>
  );
}
