import { useAppScope, scopeParams } from "../lib/scope";
import { QueryFailure } from "../components/QueryFailure";
import React from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { ExternalLink, Link2, Plus } from "lucide-react";
import {
  Badge,
  Button,
  Card,
  CopyButton,
  EmptyState,
  Modal,
  MoneyAmount,
  Switch,
  useToast,
} from "@payhex/ui";
import { shortHash } from "@payhex/shared";
import { adminApi, extractErrorMessage, unwrap } from "../lib/client";
import { useAdminI18n } from "../lib/i18n";

export function LinksPage() {
  const { t } = useAdminI18n();
  const toast = useToast();
  const qc = useQueryClient();

  const [createOpen, setCreateOpen] = React.useState(false);
  const scope = useAppScope();
  const [appId, setAppId] = React.useState(scope);
  const [slug, setSlug] = React.useState("");
  const [title, setTitle] = React.useState("");
  const [desc, setDesc] = React.useState("");
  const [amountUsd, setAmountUsd] = React.useState("");
  const [collectEmail, setCollectEmail] = React.useState(false);
  const [collectNote, setCollectNote] = React.useState(false);

  const appsQ = useQuery({
    queryKey: ["admin-apps"],
    queryFn: async () => unwrap(await adminApi.GET("/admin/v1/apps")).data ?? [],
  });
  const apps = appsQ.data ?? [];
  const appNameMap = React.useMemo(
    () => Object.fromEntries(apps.map((a) => [a.id, a.name])),
    [apps],
  );

  React.useEffect(() => {
    if (!appId && apps[0]) setAppId(apps[0].id);
  }, [apps, appId]);

  const linksQ = useQuery({
    queryKey: ["admin-links", scope],
    queryFn: async () => unwrap(await adminApi.GET("/admin/v1/payment-links", scopeParams(scope))).data ?? [],
  });

  const createMut = useMutation({
    mutationFn: async () =>
      unwrap(
        await adminApi.POST("/admin/v1/payment-links", {
          body: {
            app_id: appId,
            slug: slug.trim().toLowerCase(),
            title: title.trim(),
            description: desc.trim() || undefined,
            amount_usd: amountUsd.trim() || undefined,
            collect_email: collectEmail,
            collect_note: collectNote,
          },
        }),
      ),
    onSuccess: () => {
      toast.push(t.createLinkTitle, "ok");
      setCreateOpen(false);
      setSlug("");
      setTitle("");
      setDesc("");
      setAmountUsd("");
      qc.invalidateQueries({ queryKey: ["admin-links"] });
    },
    onError: (e) => toast.push(extractErrorMessage(e), "danger"),
  });

  const toggleMut = useMutation({
    mutationFn: async ({ id, active }: { id: string; active: boolean }) =>
      unwrap(
        await adminApi.PATCH("/admin/v1/payment-links/{id}", {
          params: { path: { id } },
          body: { active },
        }),
      ),
    onSuccess: () => qc.invalidateQueries({ queryKey: ["admin-links"] }),
    onError: (e) => toast.push(extractErrorMessage(e), "danger"),
  });

  const links = linksQ.data ?? [];

  const failed = [linksQ, appsQ].find(q => q.isError);
  if (failed) return <QueryFailure query={failed} />;

  return (
    <div className="space-y-5">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h1 className="text-xl font-semibold tracking-tight text-[var(--ph-ink)]">{t.linksTitle}</h1>
          <p className="mt-0.5 text-[13px] text-[var(--ph-ink-muted)]">{t.linksSub}</p>
        </div>
        <Button size="sm" onClick={() => setCreateOpen(true)} disabled={apps.length === 0}>
          <Plus className="h-3.5 w-3.5" />
          <span>{t.createLink}</span>
        </Button>
      </div>

      <Card className="overflow-hidden">
        {links.length === 0 && !linksQ.isLoading ? (
          <EmptyState icon={<Link2 className="h-5 w-5" />} title={t.noData} />
        ) : (
          <div className="overflow-x-auto">
            <table className="grouped-table w-full border-collapse text-left text-[13px]">
              <thead>
                <tr className="border-b border-[var(--ph-border)] bg-[var(--ph-surface-muted)] text-[11px] font-medium uppercase tracking-wide text-[var(--ph-ink-muted)]">
                  <th className="px-4 py-2.5">{t.colLinkTitle}</th>
                  <th className="px-4 py-2.5">{t.colSlug}</th>
                  <th className="px-4 py-2.5">{t.colApp}</th>
                  <th className="px-4 py-2.5 text-right">{t.colAmount}</th>
                  <th className="px-4 py-2.5">{t.colActive}</th>
                  <th className="px-4 py-2.5 text-right">{t.actions}</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-[var(--ph-border)]">
                {links.map((lnk) => (
                  <tr key={lnk.id} className="hover:bg-[var(--ph-surface-muted)]/60">
                    <td data-label={t.colLinkTitle} className="px-4 py-3">
                      <div className="font-medium text-[var(--ph-ink)]">{lnk.title}</div>
                      {lnk.description && (
                        <div className="max-w-xs truncate text-xs text-[var(--ph-ink-muted)]">{lnk.description}</div>
                      )}
                    </td>
                    <td data-label={t.colSlug} className="px-4 py-3 font-mono-num text-xs text-[var(--ph-ink-secondary)]">
                      /l/{lnk.slug}
                    </td>
                    <td data-label={t.colApp} className="px-4 py-3 text-xs text-[var(--ph-ink-secondary)]">
                      {appNameMap[lnk.app_id] ?? shortHash(lnk.app_id)}
                    </td>
                    <td data-label={t.colAmount} className="px-4 py-3 text-right">
                      {lnk.amount_micro_usd ? (
                        <MoneyAmount micro={lnk.amount_micro_usd} className="text-[13px] font-medium" />
                      ) : (
                        <Badge tone="neutral">{t.openAmountBadge}</Badge>
                      )}
                    </td>
                    <td data-label={t.colActive} className="px-4 py-3">
                      <Switch
                        checked={lnk.active}
                        onCheckedChange={(v) => toggleMut.mutate({ id: lnk.id, active: v })}
                      />
                    </td>
                    <td data-label={t.actions} className="px-4 py-3 text-right whitespace-nowrap">
                      <div className="inline-flex items-center gap-1.5">
                        <CopyButton value={lnk.url} label={t.copy} />
                        <a
                          href={lnk.url}
                          target="_blank"
                          rel="noreferrer"
                          className="rounded-md border border-[var(--ph-border)] p-1.5 text-[var(--ph-ink-muted)] hover:text-[var(--ph-ink)]"
                        >
                          <ExternalLink className="h-3.5 w-3.5" />
                        </a>
                      </div>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </Card>

      <Modal open={createOpen} onOpenChange={setCreateOpen} title={t.createLinkTitle} size="md">
        <form
          onSubmit={(e) => {
            e.preventDefault();
            createMut.mutate();
          }}
          className="space-y-3.5 text-xs"
        >
          <div>
            <label className="mb-1 block font-medium text-[var(--ph-ink-secondary)]">{t.colApp}</label>
            <select
              value={appId}
              disabled={Boolean(scope)}
              onChange={(e) => setAppId(e.target.value)}
              required
              className="w-full rounded-lg border border-[var(--ph-border)] px-3 py-2 outline-none focus:border-[var(--ph-primary)]"
            >
              {apps.map((a) => (
                <option key={a.id} value={a.id}>
                  {a.name}
                </option>
              ))}
            </select>
          </div>
          <div className="grid grid-cols-2 gap-3">
            <div>
              <label className="mb-1 block font-medium text-[var(--ph-ink-secondary)]">{t.slugLabel}</label>
              <input
                value={slug}
                onChange={(e) => setSlug(e.target.value)}
                required
                placeholder="pro-plan"
                className="w-full rounded-lg border border-[var(--ph-border)] px-3 py-2 font-mono-num outline-none focus:border-[var(--ph-primary)]"
              />
            </div>
            <div>
              <label className="mb-1 block font-medium text-[var(--ph-ink-secondary)]">{t.colAmount} (USD)</label>
              <input
                value={amountUsd}
                onChange={(e) => setAmountUsd(e.target.value)}
                placeholder={t.linkFixedAmountHint}
                className="w-full rounded-lg border border-[var(--ph-border)] px-3 py-2 font-mono-num outline-none focus:border-[var(--ph-primary)]"
              />
            </div>
          </div>
          <div>
            <label className="mb-1 block font-medium text-[var(--ph-ink-secondary)]">{t.colLinkTitle}</label>
            <input
              value={title}
              onChange={(e) => setTitle(e.target.value)}
              required
              className="w-full rounded-lg border border-[var(--ph-border)] px-3 py-2 outline-none focus:border-[var(--ph-primary)]"
            />
          </div>
          <div>
            <label className="mb-1 block font-medium text-[var(--ph-ink-secondary)]">{t.descriptionLabel}</label>
            <input
              value={desc}
              onChange={(e) => setDesc(e.target.value)}
              className="w-full rounded-lg border border-[var(--ph-border)] px-3 py-2 outline-none focus:border-[var(--ph-primary)]"
            />
          </div>
          <div className="flex items-center justify-between pt-1">
            <span className="text-[var(--ph-ink-secondary)]">{t.collectEmail}</span>
            <Switch checked={collectEmail} onCheckedChange={setCollectEmail} />
          </div>
          <div className="flex items-center justify-between">
            <span className="text-[var(--ph-ink-secondary)]">{t.collectNote}</span>
            <Switch checked={collectNote} onCheckedChange={setCollectNote} />
          </div>
          <div className="flex justify-end gap-2 pt-2">
            <Button type="button" variant="secondary" size="sm" onClick={() => setCreateOpen(false)}>
              {t.cancel}
            </Button>
            <Button type="submit" size="sm" disabled={createMut.isPending}>
              {t.createLink}
            </Button>
          </div>
        </form>
      </Modal>
    </div>
  );
}
