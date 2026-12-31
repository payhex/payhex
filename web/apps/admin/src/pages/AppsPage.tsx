import { QueryFailure } from "../components/QueryFailure";
import React from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { AppWindow, BookOpen, ExternalLink, KeyRound, Plus, Send, ShieldCheck, Vault } from "lucide-react";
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
  useToast,
} from "@payhex/ui";
import {
  adminApi,
  extractErrorMessage,
  unwrap,
  usdToMicro,
  type ApplicationView,
  type TestWebhookResult,
} from "../lib/client";
import { useAdminI18n } from "../lib/i18n";
import { StatusBadge } from "../components/StatusBadge";

interface RevealedSecret {
  title: string;
  apiKey?: string;
  webhookSecret?: string;
}

export function AppsPage() {
  const { t } = useAdminI18n();
  const toast = useToast();
  const qc = useQueryClient();

  const [createOpen, setCreateOpen] = React.useState(false);
  const [editing, setEditing] = React.useState<ApplicationView | null>(null);
  const [revealed, setRevealed] = React.useState<RevealedSecret | null>(null);
  const [testResult, setTestResult] = React.useState<TestWebhookResult | null>(null);

  // Create form state
  const [cName, setCName] = React.useState("");
  const [cBrand, setCBrand] = React.useState("");
  const [cWebhook, setCWebhook] = React.useState("");
  const [cMinDep, setCMinDep] = React.useState("5.00");
  const [cTolerance, setCTolerance] = React.useState("0.01");
  const [cHosted, setCHosted] = React.useState(true);
  const [cAutoRotate, setCAutoRotate] = React.useState(true);

  // Edit drawer state
  const [eName, setEName] = React.useState("");
  const [eBrand, setEBrand] = React.useState("");
  const [eLogo, setELogo] = React.useState("");
  const [eWebhook, setEWebhook] = React.useState("");
  const [eMinDep, setEMinDep] = React.useState("5.00");
  const [eTolerance, setETolerance] = React.useState("0.01");
  const [eIpList, setEIpList] = React.useState("");
  const [eHosted, setEHosted] = React.useState(true);
  const [eAutoRotate, setEAutoRotate] = React.useState(true);
  const [eStatus, setEStatus] = React.useState("active");

  const appsQ = useQuery({
    queryKey: ["admin-apps"],
    queryFn: async () => unwrap(await adminApi.GET("/admin/v1/apps")).data ?? [],
  });

  const overviewQ = useQuery({
    queryKey: ["admin-overview"],
    queryFn: async () => unwrap(await adminApi.GET("/admin/v1/overview")),
  });

  const appVaultsQ = useQuery({
    queryKey: ["admin-app-vaults", editing?.id],
    enabled: Boolean(editing),
    queryFn: async () =>
      unwrap(
        await adminApi.GET("/admin/v1/apps/{id}/vaults", {
          params: { path: { id: editing!.id } },
        }),
      ).data ?? [],
  });

  function openEditor(a: ApplicationView) {
    setEditing(a);
    setTestResult(null);
    setEName(a.name);
    setEBrand(a.brand_name);
    setELogo(a.brand_logo_url ?? "");
    setEWebhook(a.webhook_url);
    setEMinDep(a.min_deposit_usd);
    setETolerance(a.order_tolerance_usd);
    setEIpList((a.ip_allowlist ?? []).join("\n"));
    setEHosted(a.hosted_checkout_enabled);
    setEAutoRotate(a.auto_rotate_on_quarantine);
    setEStatus(a.status);
  }

  const createMut = useMutation({
    mutationFn: async () => {
      const minMicro = usdToMicro(cMinDep);
      const tolMicro = usdToMicro(cTolerance);
      if (minMicro < 0 || tolMicro < 0) throw new Error("Invalid USD amount");
      return unwrap(
        await adminApi.POST("/admin/v1/apps", {
          body: {
            name: cName.trim(),
            brand_name: cBrand.trim() || cName.trim(),
            webhook_url: cWebhook.trim() || undefined,
            min_deposit_micro_usd: minMicro,
            order_tolerance_micro_usd: tolMicro,
            hosted_checkout_enabled: cHosted,
            auto_rotate_on_quarantine: cAutoRotate,
          },
        }),
      );
    },
    onSuccess: (created) => {
      setCreateOpen(false);
      setCName("");
      setCBrand("");
      setCWebhook("");
      setRevealed({
        title: created.app.name,
        apiKey: created.api_key,
        webhookSecret: created.webhook_secret,
      });
      qc.invalidateQueries({ queryKey: ["admin-apps"] });
      qc.invalidateQueries({ queryKey: ["admin-overview"] });
    },
    onError: (e) => toast.push(extractErrorMessage(e), "danger"),
  });

  const patchMut = useMutation({
    mutationFn: async () => {
      if (!editing) return;
      const minMicro = usdToMicro(eMinDep);
      const tolMicro = usdToMicro(eTolerance);
      if (minMicro < 0 || tolMicro < 0) throw new Error("Invalid USD amount");
      const ips = eIpList
        .split(/[\n,]+/)
        .map((s) => s.trim())
        .filter(Boolean);
      return unwrap(
        await adminApi.PATCH("/admin/v1/apps/{id}", {
          params: { path: { id: editing.id } },
          body: {
            name: eName.trim(),
            brand_name: eBrand.trim(),
            brand_logo_url: eLogo.trim(),
            webhook_url: eWebhook.trim(),
            min_deposit_micro_usd: minMicro,
            order_tolerance_micro_usd: tolMicro,
            ip_allowlist: ips,
            hosted_checkout_enabled: eHosted,
            auto_rotate_on_quarantine: eAutoRotate,
            status: eStatus,
          },
        }),
      );
    },
    onSuccess: (updated) => {
      toast.push(t.save, "ok");
      if (updated) setEditing(updated);
      qc.invalidateQueries({ queryKey: ["admin-apps"] });
    },
    onError: (e) => toast.push(extractErrorMessage(e), "danger"),
  });

  const testWebhookMut = useMutation({
    mutationFn: async (id: string) =>
      unwrap(await adminApi.POST("/admin/v1/apps/{id}/test-webhook", { params: { path: { id } } })),
    onSuccess: (res) => {
      setTestResult(res);
      toast.push(
        res.ok ? `HTTP ${res.status_code} (${res.latency_ms}ms)` : res.error || `HTTP ${res.status_code}`,
        res.ok ? "ok" : "danger",
      );
    },
    onError: (e) => toast.push(extractErrorMessage(e), "danger"),
  });

  const rotateKeyMut = useMutation({
    mutationFn: async ({ id, kind }: { id: string; kind: "api" | "webhook" }) => {
      if (kind === "api") {
        const res = unwrap(await adminApi.POST("/admin/v1/apps/{id}/rotate-api-key", { params: { path: { id } } }));
        return { kind, secret: res.secret };
      }
      const res = unwrap(await adminApi.POST("/admin/v1/apps/{id}/rotate-webhook-secret", { params: { path: { id } } }));
      return { kind, secret: res.secret };
    },
    onSuccess: ({ kind, secret }) => {
      setRevealed({
        title: editing?.name ?? "Rotated credential",
        apiKey: kind === "api" ? secret : undefined,
        webhookSecret: kind === "webhook" ? secret : undefined,
      });
      if (kind === "webhook" && editing) {
        setEditing({ ...editing, webhook_rotation_grace_active: true });
      }
      qc.invalidateQueries({ queryKey: ["admin-apps"] });
    },
    onError: (e) => toast.push(extractErrorMessage(e), "danger"),
  });

  const apps = appsQ.data ?? [];
  const publicOrigin = (overviewQ.data?.public_origin || "").replace(/\/+$/, "");
  const docsUrl = publicOrigin ? `${publicOrigin}/v1/docs` : "";
  const specUrl = publicOrigin ? `${publicOrigin}/v1/openapi.json` : "";
  const quickstartCurl = publicOrigin
    ? `curl -sS -X POST "${publicOrigin}/v1/payment-orders" \\\n  -H "Authorization: Bearer <API_KEY>" \\\n  -H "Content-Type: application/json" \\\n  -d '{"external_order_id":"ord_001","amount_usd":"25.00"}'`
    : "";

  const failed = [appsQ, overviewQ].find(q => q.isError);
  if (failed) return <QueryFailure query={failed} />;

  return (
    <div className="space-y-5">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h1 className="text-xl font-semibold tracking-tight text-[var(--ph-ink)]">{t.appsTitle}</h1>
          <p className="mt-0.5 text-[13px] text-[var(--ph-ink-muted)]">{t.appsSub}</p>
        </div>
        <Button size="sm" onClick={() => setCreateOpen(true)}>
          <Plus className="h-3.5 w-3.5" />
          <span>{t.newApp}</span>
        </Button>
      </div>

      {publicOrigin && (
        <Card className="p-4">
          <div className="flex flex-wrap items-center justify-between gap-2 pb-3">
            <div>
              <div className="flex items-center gap-2">
                <BookOpen className="h-4 w-4 text-[var(--ph-ink-secondary)]" />
                <h2 className="text-xs font-semibold text-[var(--ph-ink)]">{t.apiEndpointsTitle}</h2>
              </div>
              <p className="mt-0.5 text-[11px] text-[var(--ph-ink-muted)]">{t.apiEndpointsSub}</p>
            </div>
            <CopyButton value={quickstartCurl} label={t.copyCurl} />
          </div>
          <div className="grid gap-2.5 md:grid-cols-3">
            {[
              { label: t.apiBaseUrl, value: publicOrigin, link: false },
              { label: t.apiDocsUrl, value: docsUrl, link: true },
              { label: t.apiSpecUrl, value: specUrl, link: true },
            ].map((item) => (
              <div
                key={item.label}
                className="flex items-center justify-between gap-2 rounded-lg border border-[var(--ph-border)] bg-[var(--ph-surface-muted)]/60 px-3 py-2"
              >
                <div className="min-w-0">
                  <div className="text-[10.5px] font-medium text-[var(--ph-ink-muted)]">{item.label}</div>
                  {item.link ? (
                    <a
                      href={item.value}
                      target="_blank"
                      rel="noreferrer"
                      className="mt-0.5 flex items-center gap-1 truncate font-mono-num text-xs text-[var(--ph-primary)] hover:underline"
                    >
                      <span className="truncate">{item.value}</span>
                      <ExternalLink className="h-3 w-3 shrink-0" />
                    </a>
                  ) : (
                    <div className="mt-0.5 truncate font-mono-num text-xs text-[var(--ph-ink)]">{item.value}</div>
                  )}
                </div>
                <CopyButton value={item.value} />
              </div>
            ))}
          </div>
        </Card>
      )}

      <Card className="overflow-hidden">
        {apps.length === 0 && !appsQ.isLoading ? (
          <EmptyState icon={<AppWindow className="h-5 w-5" />} title={t.noData} />
        ) : (
          <div className="overflow-x-auto">
            <table className="w-full border-collapse text-left text-[13px]">
              <thead>
                <tr className="border-b border-[var(--ph-border)] bg-[var(--ph-surface-muted)] text-[11px] font-medium uppercase tracking-wide text-[var(--ph-ink-muted)]">
                  <th className="px-5 py-2.5">{t.appName}</th>
                  <th className="px-4 py-2.5">{t.apiKeyCol}</th>
                  <th className="px-4 py-2.5">{t.webhookUrl}</th>
                  <th className="px-4 py-2.5 text-right">{t.minDepositUsd}</th>
                  <th className="px-4 py-2.5">{t.checkoutCol}</th>
                  <th className="px-5 py-2.5">{t.status}</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-[var(--ph-border)]">
                {apps.map((a) => (
                  <tr
                    key={a.id}
                    onClick={() => openEditor(a)}
                    className="cursor-pointer hover:bg-[var(--ph-surface-muted)]/70"
                  >
                    <td className="px-5 py-3">
                      <div className="font-medium text-[var(--ph-ink)]">{a.name}</div>
                      <div className="font-mono-num text-[11px] text-[var(--ph-ink-faint)]">{a.id}</div>
                    </td>
                    <td className="px-4 py-3 font-mono-num text-xs text-[var(--ph-ink-secondary)]">
                      {a.api_key_prefix}…
                    </td>
                    <td className="px-4 py-3 max-w-[240px]">
                      <div className="truncate font-mono-num text-xs text-[var(--ph-ink-muted)]">
                        {a.webhook_url || "—"}
                      </div>
                      {a.webhook_rotation_grace_active && (
                        <Badge tone="info" className="mt-1">{t.webhookGraceBadge}</Badge>
                      )}
                    </td>
                    <td className="px-4 py-3 text-right">
                      <MoneyAmount micro={a.min_deposit_micro_usd} className="text-xs font-medium" />
                    </td>
                    <td className="px-4 py-3">
                      <Badge tone={a.hosted_checkout_enabled ? "info" : "neutral"}>
                        {a.hosted_checkout_enabled ? t.hostedBadge : t.headlessBadge}
                      </Badge>
                    </td>
                    <td className="px-5 py-3">
                      <StatusBadge status={a.status} />
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </Card>

      {/* Edit Application Drawer */}
      <Drawer
        open={Boolean(editing)}
        onOpenChange={(o) => !o && setEditing(null)}
        title={editing?.name ?? t.appConfigTitle}
        subtitle={editing ? <span className="font-mono-num">{editing.id}</span> : undefined}
        footer={
          <div className="flex justify-end gap-2">
            <Button variant="secondary" size="sm" onClick={() => setEditing(null)}>
              {t.cancel}
            </Button>
            <Button size="sm" onClick={() => patchMut.mutate()} disabled={patchMut.isPending}>
              {patchMut.isPending ? t.saving : t.save}
            </Button>
          </div>
        }
      >
        {editing && (
          <div className="space-y-4 text-xs">
            <div className="grid grid-cols-2 gap-3">
              <div>
                <label className="mb-1 block font-medium text-[var(--ph-ink-secondary)]">{t.appName}</label>
                <input
                  value={eName}
                  onChange={(e) => setEName(e.target.value)}
                  className="w-full rounded-lg border border-[var(--ph-border)] px-3 py-2 text-xs outline-none focus:border-[var(--ph-primary)]"
                />
              </div>
              <div>
                <label className="mb-1 block font-medium text-[var(--ph-ink-secondary)]">{t.status}</label>
                <select
                  value={eStatus}
                  onChange={(e) => setEStatus(e.target.value)}
                  className="w-full rounded-lg border border-[var(--ph-border)] bg-white px-3 py-2 text-xs outline-none focus:border-[var(--ph-primary)]"
                >
                  <option value="active">{t.st_active}</option>
                  <option value="disabled">{t.st_disabled}</option>
                </select>
              </div>
            </div>

            <div className="grid grid-cols-2 gap-3">
              <div>
                <label className="mb-1 block font-medium text-[var(--ph-ink-secondary)]">{t.brandName}</label>
                <input
                  value={eBrand}
                  onChange={(e) => setEBrand(e.target.value)}
                  className="w-full rounded-lg border border-[var(--ph-border)] px-3 py-2 text-xs outline-none focus:border-[var(--ph-primary)]"
                />
              </div>
              <div>
                <label className="mb-1 block font-medium text-[var(--ph-ink-secondary)]">{t.brandLogo}</label>
                <input
                  value={eLogo}
                  onChange={(e) => setELogo(e.target.value)}
                  placeholder="https://..."
                  className="w-full rounded-lg border border-[var(--ph-border)] px-3 py-2 text-xs outline-none focus:border-[var(--ph-primary)]"
                />
              </div>
            </div>

            <div>
              <div className="mb-1 flex items-center justify-between">
                <label className="font-medium text-[var(--ph-ink-secondary)]">{t.webhookUrl}</label>
                {editing.webhook_url && (
                  <button
                    type="button"
                    disabled={testWebhookMut.isPending}
                    onClick={() => testWebhookMut.mutate(editing.id)}
                    className="inline-flex items-center gap-1 text-[11px] font-medium text-[var(--ph-primary)] hover:underline cursor-pointer"
                  >
                    <Send className="h-3 w-3" />
                    <span>{t.testWebhook}</span>
                  </button>
                )}
              </div>
              <input
                value={eWebhook}
                onChange={(e) => setEWebhook(e.target.value)}
                placeholder="https://api.example.com/webhooks/payhex"
                className="w-full rounded-lg border border-[var(--ph-border)] px-3 py-2 font-mono-num text-xs outline-none focus:border-[var(--ph-primary)]"
              />
              {testResult && (
                <div
                  className={`mt-2 rounded-lg border px-3 py-2 font-mono-num text-[11px] ${
                    testResult.ok
                      ? "border-[#abefc6] bg-[var(--ph-ok-bg)] text-[var(--ph-ok-ink)]"
                      : "border-[#fecdca] bg-[var(--ph-danger-bg)] text-[var(--ph-danger-ink)]"
                  }`}
                >
                  {testResult.ok
                    ? `OK · HTTP ${testResult.status_code} · ${testResult.latency_ms}ms`
                    : `FAILED · HTTP ${testResult.status_code} · ${testResult.error || "non-2xx"}`}
                </div>
              )}
            </div>

            <div className="grid grid-cols-2 gap-3">
              <div>
                <label className="mb-1 block font-medium text-[var(--ph-ink-secondary)]">{t.minDepositUsd}</label>
                <input
                  value={eMinDep}
                  onChange={(e) => setEMinDep(e.target.value)}
                  className="w-full rounded-lg border border-[var(--ph-border)] px-3 py-2 font-mono-num text-xs outline-none focus:border-[var(--ph-primary)]"
                />
              </div>
              <div>
                <label className="mb-1 block font-medium text-[var(--ph-ink-secondary)]">{t.orderToleranceUsd}</label>
                <input
                  value={eTolerance}
                  onChange={(e) => setETolerance(e.target.value)}
                  className="w-full rounded-lg border border-[var(--ph-border)] px-3 py-2 font-mono-num text-xs outline-none focus:border-[var(--ph-primary)]"
                />
              </div>
            </div>

            <div>
              <label className="mb-1 block font-medium text-[var(--ph-ink-secondary)]">{t.ipAllowlist}</label>
              <textarea
                rows={3}
                value={eIpList}
                onChange={(e) => setEIpList(e.target.value)}
                placeholder="203.0.113.10&#10;10.0.0.0/8"
                className="w-full rounded-lg border border-[var(--ph-border)] px-3 py-2 font-mono-num text-xs outline-none focus:border-[var(--ph-primary)]"
              />
            </div>

            <div className="space-y-2">
              <div className="flex items-center justify-between rounded-lg border border-[var(--ph-border)] px-3 py-2.5">
                <span>{t.hostedCheckout}</span>
                <Switch checked={eHosted} onCheckedChange={setEHosted} />
              </div>
              <div className="flex items-center justify-between rounded-lg border border-[var(--ph-border)] px-3 py-2.5">
                <span>{t.autoRotate}</span>
                <Switch checked={eAutoRotate} onCheckedChange={setEAutoRotate} />
              </div>
            </div>

            {/* Credentials & Dual-Secret Grace */}
            <div className="space-y-2 border-t border-[var(--ph-border)] pt-4">
              <div className="flex items-center justify-between">
                <span className="text-[11px] font-semibold uppercase tracking-wide text-[var(--ph-ink-muted)]">
                  {t.credentialsSaltLabel}
                </span>
                {editing.webhook_rotation_grace_active && (
                  <Badge tone="info" dot>{t.webhookGraceBadge}</Badge>
                )}
              </div>
              <div className="flex items-center justify-between rounded-lg border border-[var(--ph-border)] bg-[var(--ph-surface-muted)] px-3 py-2 font-mono-num text-[11px]">
                <span className="truncate">{editing.app_hash_hex}</span>
                <CopyButton value={editing.app_hash_hex} iconOnly />
              </div>
              <div className="grid grid-cols-2 gap-2">
                <Button
                  type="button"
                  variant="secondary"
                  size="sm"
                  disabled={rotateKeyMut.isPending}
                  onClick={() => rotateKeyMut.mutate({ id: editing.id, kind: "api" })}
                >
                  <KeyRound className="h-3.5 w-3.5" />
                  <span>{t.rotateApiKey}</span>
                </Button>
                <Button
                  type="button"
                  variant="secondary"
                  size="sm"
                  disabled={rotateKeyMut.isPending}
                  onClick={() => rotateKeyMut.mutate({ id: editing.id, kind: "webhook" })}
                >
                  <ShieldCheck className="h-3.5 w-3.5" />
                  <span>{t.rotateWebhookSecret}</span>
                </Button>
              </div>
            </div>

            {/* Read-Only On-Chain Resolved Vaults */}
            <div className="space-y-2 border-t border-[var(--ph-border)] pt-4">
              <div className="flex items-center gap-1.5 text-[11px] font-semibold uppercase tracking-wide text-[var(--ph-ink-muted)]">
                <Vault className="h-3.5 w-3.5" />
                <span>{t.resolvedVaultsTitle}</span>
              </div>
              {appVaultsQ.isError ? <QueryFailure query={appVaultsQ} /> : appVaultsQ.isLoading ? (
                <div className="text-xs text-[var(--ph-ink-muted)]">{t.loading}</div>
              ) : (
                <div className="space-y-1.5">
                  {(appVaultsQ.data ?? []).map((v) => (
                    <div
                      key={v.chain_code}
                      className="flex items-center justify-between gap-2 rounded-lg border border-[var(--ph-border)] bg-[var(--ph-surface-muted)]/60 px-3 py-2"
                    >
                      <div className="flex items-center gap-2">
                        <ChainIcon chain={v.chain_code} className="h-4 w-4 shrink-0" />
                        <span className="font-medium text-[var(--ph-ink)]">{v.display_name}</span>
                      </div>
                      {v.error ? (
                        <Badge tone="warn" title={v.error}>{v.error.slice(0, 26)}</Badge>
                      ) : v.vault_address ? (
                        <div className="flex items-center gap-1.5">
                          <Badge tone={v.is_override ? "info" : "neutral"}>
                            {v.is_override ? t.vaultOverrideBadge : t.vaultDefaultBadge}
                          </Badge>
                          <AddressPill value={v.vault_address} explorerUrl={v.explorer_url} head={6} tail={4} />
                        </div>
                      ) : (
                        <span className="text-[var(--ph-ink-faint)]">—</span>
                      )}
                    </div>
                  ))}
                </div>
              )}
            </div>
          </div>
        )}
      </Drawer>

      {/* Create App Modal */}
      <Modal open={createOpen} onOpenChange={setCreateOpen} title={t.createAppTitle} size="md">
        <form
          onSubmit={(e) => {
            e.preventDefault();
            createMut.mutate();
          }}
          className="space-y-3.5 text-xs"
        >
          <div className="grid grid-cols-2 gap-3">
            <div>
              <label className="mb-1 block font-medium text-[var(--ph-ink-secondary)]">{t.appName}</label>
              <input
                value={cName}
                onChange={(e) => setCName(e.target.value)}
                required
                placeholder="Acme Cloud"
                className="w-full rounded-lg border border-[var(--ph-border)] px-3 py-2 outline-none focus:border-[var(--ph-primary)]"
              />
            </div>
            <div>
              <label className="mb-1 block font-medium text-[var(--ph-ink-secondary)]">{t.brandName}</label>
              <input
                value={cBrand}
                onChange={(e) => setCBrand(e.target.value)}
                placeholder="Acme Pay"
                className="w-full rounded-lg border border-[var(--ph-border)] px-3 py-2 outline-none focus:border-[var(--ph-primary)]"
              />
            </div>
          </div>
          <div>
            <label className="mb-1 block font-medium text-[var(--ph-ink-secondary)]">{t.webhookUrl}</label>
            <input
              value={cWebhook}
              onChange={(e) => setCWebhook(e.target.value)}
              placeholder="https://api.example.com/webhooks/payhex"
              className="w-full rounded-lg border border-[var(--ph-border)] px-3 py-2 font-mono-num outline-none focus:border-[var(--ph-primary)]"
            />
          </div>
          <div className="grid grid-cols-2 gap-3">
            <div>
              <label className="mb-1 block font-medium text-[var(--ph-ink-secondary)]">{t.minDepositUsd}</label>
              <input
                value={cMinDep}
                onChange={(e) => setCMinDep(e.target.value)}
                className="w-full rounded-lg border border-[var(--ph-border)] px-3 py-2 font-mono-num outline-none focus:border-[var(--ph-primary)]"
              />
            </div>
            <div>
              <label className="mb-1 block font-medium text-[var(--ph-ink-secondary)]">{t.orderToleranceUsd}</label>
              <input
                value={cTolerance}
                onChange={(e) => setCTolerance(e.target.value)}
                className="w-full rounded-lg border border-[var(--ph-border)] px-3 py-2 font-mono-num outline-none focus:border-[var(--ph-primary)]"
              />
            </div>
          </div>
          <div className="flex items-center justify-between rounded-lg border border-[var(--ph-border)] px-3 py-2">
            <span>{t.hostedCheckout}</span>
            <Switch checked={cHosted} onCheckedChange={setCHosted} />
          </div>
          <div className="flex items-center justify-between rounded-lg border border-[var(--ph-border)] px-3 py-2">
            <span>{t.autoRotate}</span>
            <Switch checked={cAutoRotate} onCheckedChange={setCAutoRotate} />
          </div>
          <div className="flex justify-end gap-2 pt-1">
            <Button type="button" variant="secondary" size="sm" onClick={() => setCreateOpen(false)}>
              {t.cancel}
            </Button>
            <Button type="submit" size="sm" disabled={createMut.isPending}>
              {createMut.isPending ? t.saving : t.newApp}
            </Button>
          </div>
        </form>
      </Modal>

      {/* One-time Secret Reveal Modal */}
      <Modal
        open={Boolean(revealed)}
        onOpenChange={(o) => !o && setRevealed(null)}
        title={t.credentialsOnceTitle}
        description={t.credentialsOnceDesc}
        size="md"
      >
        {revealed && (
          <div className="space-y-3 text-xs">
            {revealed.apiKey && (
              <div>
                <div className="mb-1 font-medium text-[var(--ph-ink-secondary)]">{t.apiKeyLabel}</div>
                <div className="flex items-center justify-between gap-2 rounded-lg border border-[var(--ph-border)] bg-[var(--ph-surface-muted)] px-3 py-2 font-mono-num">
                  <span className="break-all">{revealed.apiKey}</span>
                  <CopyButton value={revealed.apiKey} iconOnly />
                </div>
              </div>
            )}
            {revealed.webhookSecret && (
              <div>
                <div className="mb-1 font-medium text-[var(--ph-ink-secondary)]">{t.webhookSecretLabel}</div>
                <div className="flex items-center justify-between gap-2 rounded-lg border border-[var(--ph-border)] bg-[var(--ph-surface-muted)] px-3 py-2 font-mono-num">
                  <span className="break-all">{revealed.webhookSecret}</span>
                  <CopyButton value={revealed.webhookSecret} iconOnly />
                </div>
              </div>
            )}
            <div className="flex justify-end pt-1">
              <Button size="sm" onClick={() => setRevealed(null)}>
                {t.close}
              </Button>
            </div>
          </div>
        )}
      </Modal>
    </div>
  );
}
