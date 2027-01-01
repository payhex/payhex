import { useAppScope } from "../lib/scope";
import { QueryFailure } from "./QueryFailure";
import React from "react";
import { useNavigate } from "react-router";
import { useQuery } from "@tanstack/react-query";
import { ArrowDownLeft, ArrowRight, Receipt, Search, UserCheck, X } from "lucide-react";
import { CommandDialog, MoneyAmount } from "@payhex/ui";
import { shortHash } from "@payhex/shared";
import { adminApi, unwrap } from "../lib/client";
import { useAdminI18n } from "../lib/i18n";
import { StatusBadge } from "./StatusBadge";

export function CommandSearch({ open, onOpenChange }: { open: boolean; onOpenChange: (open: boolean) => void }) {
  const appId = useAppScope();
  const navigate = useNavigate();
  const { t } = useAdminI18n();
  const results = React.useRef<HTMLDivElement>(null);
  const [raw, setRaw] = React.useState("");
  const [debounced, setDebounced] = React.useState("");

  React.useEffect(() => {
    const id = window.setTimeout(() => setDebounced(raw.trim()), 200);
    return () => window.clearTimeout(id);
  }, [raw]);

  React.useEffect(() => {
    if (!open) {
      setRaw("");
      setDebounced("");
    }
  }, [open]);

  const searchQ = useQuery({
    queryKey: ["admin-search", appId, debounced],
    enabled: open && debounced.length >= 2,
    queryFn: async () =>
      unwrap(
        await adminApi.GET("/admin/v1/search", {
          params: { query: { app_id: appId || undefined, q: debounced } },
        }),
      ),
  });

  const transfers = searchQ.data?.transfers ?? [];
  const orders = searchQ.data?.orders ?? [];
  const deposits = searchQ.data?.deposit_accounts ?? [];
  const hasAny = transfers.length > 0 || orders.length > 0 || deposits.length > 0;

  function move(e: React.KeyboardEvent) {
    if (e.nativeEvent.isComposing || raw.trim() !== debounced) return;
    const choices = Array.from(results.current?.querySelectorAll("button") ?? []);
    const index = choices.findIndex((node) => node === e.target);
    if (e.key === "Enter" && index < 0 && choices.length) {
      e.preventDefault();
      choices[0].click();
    }
    if (e.key !== "ArrowDown" && e.key !== "ArrowUp") return;
    e.preventDefault();
    const next = index + (e.key === "ArrowDown" ? 1 : -1);
    if (next < 0) results.current?.parentElement?.querySelector("input")?.focus();
    else choices[next]?.focus();
  }

  function go(path: string) {
    onOpenChange(false);
    navigate(path);
  }

  return (
    <CommandDialog open={open} onOpenChange={onOpenChange}>
      <div className="flex items-center gap-2.5 border-b border-[var(--ph-border)] px-4 py-3">
        <Search className="h-4 w-4 shrink-0 text-[var(--ph-ink-faint)]" />
        <input
          onKeyDown={move}
          autoFocus
          value={raw}
          onChange={(e) => setRaw(e.target.value)}
          placeholder={t.searchPlaceholder}
          className="flex-1 bg-transparent text-sm text-[var(--ph-ink)] outline-none placeholder:text-[var(--ph-ink-faint)]"
        />
        {raw && (
          <button
            type="button"
            onClick={() => setRaw("")}
            className="rounded p-0.5 text-[var(--ph-ink-faint)] hover:text-[var(--ph-ink)] cursor-pointer"
          >
            <X className="h-3.5 w-3.5" />
          </button>
        )}
        <kbd className="rounded border border-[var(--ph-border)] bg-[var(--ph-surface-muted)] px-1.5 py-0.5 font-mono-num text-[10px] text-[var(--ph-ink-muted)]">
          ESC
        </kbd>
      </div>

      <div ref={results} onKeyDown={move} className="overflow-y-auto p-2">
        {debounced.length < 2 ? (
          <p className="px-3 py-8 text-center text-xs text-[var(--ph-ink-muted)]">{t.searchEmpty}</p>
        ) : searchQ.isError ? (
          <QueryFailure query={searchQ} />
        ) : searchQ.isLoading ? (
          <p className="px-3 py-8 text-center text-xs text-[var(--ph-ink-muted)]">{t.loading}</p>
        ) : !hasAny ? (
          <p className="px-3 py-8 text-center text-xs text-[var(--ph-ink-muted)]">{t.searchNoResults}</p>
        ) : (
          <div className="space-y-3 py-1">
            {transfers.length > 0 && (
              <div>
                <div className="px-2.5 pb-1 text-[10px] font-semibold uppercase tracking-wider text-[var(--ph-ink-faint)]">
                  {t.navTransfers}
                </div>
                {transfers.map((tx) => (
                  <button
                    key={tx.id}
                    type="button"
                    onClick={() =>
                      go(`/transfers?q=${encodeURIComponent(tx.tx_hash)}&inspect=${encodeURIComponent(tx.id)}`)
                    }
                    className="flex w-full items-center justify-between gap-3 rounded-lg px-2.5 py-2 text-left hover:bg-[var(--ph-surface-hover)] cursor-pointer"
                  >
                    <div className="flex min-w-0 items-center gap-2.5">
                      <ArrowDownLeft className="h-3.5 w-3.5 shrink-0 text-[var(--ph-ink-muted)]" />
                      <div className="min-w-0">
                        <div className="truncate font-mono-num text-xs font-medium text-[var(--ph-ink)]">
                          {shortHash(tx.tx_hash, 10, 8)}
                        </div>
                        <div className="truncate text-[11px] text-[var(--ph-ink-muted)]">
                          {tx.chain_code.toUpperCase()} · {tx.token_symbol} · {shortHash(tx.to_address)}
                        </div>
                      </div>
                    </div>
                    <div className="flex shrink-0 items-center gap-2">
                      <MoneyAmount micro={tx.amount_micro_usd} className="text-xs font-medium" />
                      <StatusBadge status={tx.status} />
                      <ArrowRight className="h-3.5 w-3.5 text-[var(--ph-ink-faint)]" />
                    </div>
                  </button>
                ))}
              </div>
            )}

            {orders.length > 0 && (
              <div>
                <div className="px-2.5 pb-1 text-[10px] font-semibold uppercase tracking-wider text-[var(--ph-ink-faint)]">
                  {t.navOrders}
                </div>
                {orders.map((ord) => (
                  <button
                    key={ord.id}
                    type="button"
                    onClick={() =>
                      go(
                        `/orders?q=${encodeURIComponent(ord.external_order_id || ord.id)}&inspect=${encodeURIComponent(ord.id)}`,
                      )
                    }
                    className="flex w-full items-center justify-between gap-3 rounded-lg px-2.5 py-2 text-left hover:bg-[var(--ph-surface-hover)] cursor-pointer"
                  >
                    <div className="flex min-w-0 items-center gap-2.5">
                      <Receipt className="h-3.5 w-3.5 shrink-0 text-[var(--ph-ink-muted)]" />
                      <div className="min-w-0">
                        <div className="truncate font-mono-num text-xs font-medium text-[var(--ph-ink)]">
                          {ord.external_order_id || ord.id}
                        </div>
                        <div className="truncate text-[11px] text-[var(--ph-ink-muted)]">{ord.id}</div>
                      </div>
                    </div>
                    <div className="flex shrink-0 items-center gap-2">
                      <MoneyAmount micro={ord.amount_micro_usd} className="text-xs font-medium" />
                      <StatusBadge status={ord.status} />
                      <ArrowRight className="h-3.5 w-3.5 text-[var(--ph-ink-faint)]" />
                    </div>
                  </button>
                ))}
              </div>
            )}

            {deposits.length > 0 && (
              <div>
                <div className="px-2.5 pb-1 text-[10px] font-semibold uppercase tracking-wider text-[var(--ph-ink-faint)]">
                  {t.navAccounts}
                </div>
                {deposits.map((dep) => (
                  <button
                    key={dep.id}
                    type="button"
                    onClick={() =>
                      go(
                        `/accounts?q=${encodeURIComponent(dep.external_user_id)}&inspect=${encodeURIComponent(dep.id)}`,
                      )
                    }
                    className="flex w-full items-center justify-between gap-3 rounded-lg px-2.5 py-2 text-left hover:bg-[var(--ph-surface-hover)] cursor-pointer"
                  >
                    <div className="flex min-w-0 items-center gap-2.5">
                      <UserCheck className="h-3.5 w-3.5 shrink-0 text-[var(--ph-ink-muted)]" />
                      <div className="min-w-0">
                        <div className="truncate text-xs font-medium text-[var(--ph-ink)]">{dep.external_user_id}</div>
                        <div className="truncate font-mono-num text-[11px] text-[var(--ph-ink-muted)]">
                          {shortHash(dep.active_address, 8, 6)} · {dep.app_name}
                        </div>
                      </div>
                    </div>
                    <div className="flex shrink-0 items-center gap-2">
                      <MoneyAmount micro={dep.credited_micro_usd} className="text-xs font-medium" />
                      <ArrowRight className="h-3.5 w-3.5 text-[var(--ph-ink-faint)]" />
                    </div>
                  </button>
                ))}
              </div>
            )}
          </div>
        )}
      </div>
    </CommandDialog>
  );
}
