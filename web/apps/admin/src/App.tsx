import { ApplicationScope, scopeParams } from "./lib/scope";
import { QueryFailure } from "./components/QueryFailure";
import React from "react";
import { BrowserRouter, useLocation, useSearchParams, NavLink, Navigate, Route, Routes } from "react-router";
import { QueryClient, QueryClientProvider, useQuery } from "@tanstack/react-query";
import {
  Activity,
  AppWindow,
  ArrowDownLeft,
  ChevronsUpDown,
  Grid2X2,
  Link2,
  Menu,
  X,
  LogOut,
  Receipt,
  Search,
  Settings,
  ShieldCheck,
  UserCheck,
  Wallet,
  Webhook,
} from "lucide-react";
import { Button, Card, PayHexMark, ToastProvider, cn } from "@payhex/ui";
import { adminApi, unwrap } from "./lib/client";
import { AdminI18nProvider, useAdminI18n } from "./lib/i18n";
import { CommandSearch } from "./components/CommandSearch";
import {
  AccountsPage,
  AppsPage,
  CompliancePage,
  LinksPage,
  OrdersPage,
  OverviewPage,
  SystemPage,
  TransfersPage,
  TreasuryPage,
  WebhooksPage,
} from "./pages";

const queryClient = new QueryClient({
  defaultOptions: {
    queries: { staleTime: 5000, refetchOnWindowFocus: false },
  },
});

function LoginScreen({
  totpRequired,
  devMode,
  onLoggedIn,
}: {
  totpRequired: boolean;
  devMode: boolean;
  onLoggedIn: () => void;
}) {
  const { t, locale, setLocale } = useAdminI18n();
  const [email, setEmail] = React.useState("admin@payhex.local");
  const [password, setPassword] = React.useState("");
  const [totp, setTotp] = React.useState("");
  const [err, setErr] = React.useState("");
  const [loading, setLoading] = React.useState(false);

  async function onSubmit(e: React.FormEvent) {
    e.preventDefault();
    if (totpRequired && !/^\d{6}$/.test(totp.trim())) {
      setErr(t.loginTotpInvalid);
      return;
    }
    setLoading(true);
    setErr("");
    try {
      const resp = await fetch("/admin/v1/auth/login", {
        method: "POST",
        credentials: "include",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ email, password, totp_code: totp.trim() }),
      });
      if (!resp.ok) {
        setErr(resp.status === 429 ? t.loginRateLimit : t.loginInvalid);
        return;
      }
      onLoggedIn();
    } catch {
      setErr(t.loginNetworkError);
    } finally {
      setLoading(false);
    }
  }

  return (
    <div className="flex min-h-screen flex-col items-center justify-center bg-[var(--ph-shell)] p-4">
      <Card className="w-full max-w-[380px] p-7">
        <div className="mb-5 flex items-center justify-between gap-3">
          <div className="flex items-center gap-2.5">
            <PayHexMark className="h-7 w-7" />
            <div>
              <div className="text-[15px] font-semibold tracking-tight text-[var(--ph-ink)]">{t.loginTitle}</div>
              <div className="text-[11px] text-[var(--ph-ink-muted)]">{t.loginSubtitle}</div>
            </div>
          </div>
          <button
            type="button"
            onClick={() => setLocale(locale === "en" ? "zh-CN" : "en")}
            className="rounded-md border border-[var(--ph-border)] px-2 py-0.5 text-[11px] font-medium text-[var(--ph-ink-secondary)] hover:bg-[var(--ph-surface-hover)] cursor-pointer"
          >
            {locale === "en" ? "中文" : "EN"}
          </button>
        </div>

        {devMode && !totpRequired && (
          <div className="mb-4 rounded-lg border border-[#b2ddff] bg-[var(--ph-info-bg)] px-3 py-2 text-[11px] text-[var(--ph-info-ink)]">
            {t.loginDevBanner}
          </div>
        )}

        <form onSubmit={onSubmit} className="space-y-3.5">
          <div>
            <label className="mb-1 block text-xs font-medium text-[var(--ph-ink-secondary)]">{t.loginEmail}</label>
            <input
              type="email"
              value={email}
              onChange={(e) => setEmail(e.target.value)}
              required
              autoComplete="username"
              className="w-full rounded-lg border border-[var(--ph-border)] bg-[var(--ph-surface-muted)] px-3 py-2 text-sm outline-none focus:border-[var(--ph-primary)] focus:bg-white"
            />
          </div>
          <div>
            <label className="mb-1 block text-xs font-medium text-[var(--ph-ink-secondary)]">{t.loginPassword}</label>
            <input
              type="password"
              value={password}
              onChange={(e) => setPassword(e.target.value)}
              required
              autoComplete="current-password"
              className="w-full rounded-lg border border-[var(--ph-border)] bg-[var(--ph-surface-muted)] px-3 py-2 text-sm outline-none focus:border-[var(--ph-primary)] focus:bg-white"
            />
          </div>
          {totpRequired && (
            <div>
              <label className="mb-1 block text-xs font-medium text-[var(--ph-ink-secondary)]">
                {t.loginTotp} <span className="text-[var(--ph-danger-ink)]">*</span>
              </label>
              <input
                value={totp}
                onChange={(e) => setTotp(e.target.value.replace(/\D/g, "").slice(0, 6))}
                required
                inputMode="numeric"
                maxLength={6}
                autoComplete="one-time-code"
                placeholder={t.loginTotpPlaceholder}
                className="w-full rounded-lg border border-[var(--ph-border)] bg-[var(--ph-surface-muted)] px-3 py-2 font-mono-num text-sm tracking-[0.2em] outline-none focus:border-[var(--ph-primary)] focus:bg-white"
              />
            </div>
          )}
          {err && (
            <p className="rounded-lg border border-[#fecdca] bg-[var(--ph-danger-bg)] px-3 py-2 text-xs text-[var(--ph-danger-ink)]">
              {err}
            </p>
          )}
          <Button type="submit" className="w-full" disabled={loading}>
            {loading ? t.loginSigningIn : t.loginButton}
          </Button>
        </form>
      </Card>
    </div>
  );
}

function ConsoleLayout({
  devMode,
  email,
  mode,
  onSignOut,
}: {
  email: string;
  mode: string;
  devMode: boolean;
  onSignOut: () => void;
}) {
  const { t, locale, setLocale } = useAdminI18n();
  const [searchOpen, setSearchOpen] = React.useState(false);

  const [menuOpen, setMenuOpen] = React.useState(false);
  const location = useLocation();
  const [scopeParamsURL, setScopeParams] = useSearchParams();
  const [appId, setAppId] = React.useState(() => {
    try { return sessionStorage.getItem("payhex-console-app") ?? ""; }
    catch { return ""; }
  });
  function switchApp(id: string) {
    if (!location.pathname.startsWith("/system") && !location.pathname.startsWith("/apps")) {
      const next = new URLSearchParams(scopeParamsURL);
      next.delete("inspect");
      setScopeParams(next, { replace: true });
    }
    setAppId(id);
    try { sessionStorage.setItem("payhex-console-app", id); } catch { /* Keep the in-memory filter. */ }
    setMenuOpen(false);
  }
  const appsQ = useQuery({
    queryKey: ["admin-apps"],
    queryFn: async () => unwrap(await adminApi.GET("/admin/v1/apps")).data ?? [],
  });
  const activeApp = appsQ.data?.find(app => app.id === appId);
  const overviewQ = useQuery({
    queryKey: ["admin-overview", appId],
    queryFn: async () => unwrap(await adminApi.GET("/admin/v1/overview", scopeParams(appId))),
    refetchInterval: 15_000,
  });

  React.useEffect(() => {
    function onKeyDown(e: KeyboardEvent) {
      if (e.key === "Escape") setMenuOpen(false);
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === "k") {
        e.preventDefault();
        setSearchOpen((prev) => !prev);
        setMenuOpen(false);
      }
    }
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, []);

  const ov = overviewQ.data;
  const groups = [
    {
      title: t.groupPayments,
      items: [
        { to: "/", end: true, label: t.navOverview, icon: Activity, badge: 0, tone: "neutral" as const },
        { to: "/transfers", end: false, label: t.navTransfers, icon: ArrowDownLeft, badge: 0, tone: "neutral" as const },
        { to: "/orders", end: false, label: t.navOrders, icon: Receipt, badge: 0, tone: "neutral" as const },
        { to: "/accounts", end: false, label: t.navAccounts, icon: UserCheck, badge: 0, tone: "neutral" as const },
        { to: "/links", end: false, label: t.navLinks, icon: Link2, badge: 0, tone: "neutral" as const },
      ],
    },
    {
      title: t.groupRisk,
      items: [
        {
          to: "/compliance",
          end: false,
          label: t.navCompliance,
          icon: ShieldCheck,
          badge: ov?.pending_reviews ?? 0,
          tone: "warn" as const,
        },
        {
          to: "/treasury",
          end: false,
          label: t.navTreasury,
          icon: Wallet,
          badge: ov?.attention_sweeps ?? 0,
          tone: "danger" as const,
        },
      ],
    },
    {
      title: t.groupPlatform,
      items: [
        { to: "/apps", end: false, label: t.navApps, icon: AppWindow, badge: 0, tone: "neutral" as const },
        {
          to: "/webhooks",
          end: false,
          label: t.navWebhooks,
          icon: Webhook,
          badge: ov?.exhausted_webhooks ?? 0,
          tone: "danger" as const,
        },
        { to: "/system", end: false, label: t.navSystem, icon: Settings, badge: 0, tone: "neutral" as const },
      ],
    },
  ];

  return (
    <ApplicationScope.Provider value={appId}>
    <div className="console-shell flex min-h-screen bg-[var(--ph-surface)]">
      <aside data-expanded={menuOpen} className="sticky top-0 flex h-screen w-[232px] shrink-0 flex-col border-r border-[var(--ph-border)] bg-[var(--ph-shell)]">
        <div className="console-tools space-y-3 p-3.5">
          <button type="button" className="console-menu" aria-controls="console-nav" aria-expanded={menuOpen}
            aria-label={locale === "en" ? "Navigation" : "导航"} onClick={() => setMenuOpen(!menuOpen)}>
            {menuOpen ? <X size={22} /> : <Menu size={22} />}
          </button>
          <div className="console-title flex items-center justify-between px-1.5">
            <div className="flex items-center gap-2">
              <PayHexMark className="h-6 w-6" />
              <span className="text-[14px] font-semibold tracking-tight text-[var(--ph-ink)]">PayHex Console</span>
            </div>
            <span className="rounded bg-[#eaecf0] px-1.5 py-0.5 font-mono-num text-[10px] font-medium text-[var(--ph-ink-secondary)]">
              v1.1
            </span>
          </div>

          <label className="console-scope">
            <span>{activeApp ? Array.from(activeApp.name)[0]?.toUpperCase() : <Grid2X2 size={15} />}</span>
            <strong className="truncate">{activeApp?.name || appId || t.allApps}</strong>
            <ChevronsUpDown className="ml-auto shrink-0 text-[var(--ph-ink-muted)]" size={15} />
            <select value={appId} aria-label={t.appScope} onChange={e => switchApp(e.target.value)}>
              <option value="">{t.allApps}</option>
              {appsQ.data?.map(a => <option key={a.id} value={a.id}>{a.name}</option>)}
            </select>
          </label>
          {appsQ.isError && <button type="button" className="text-xs text-[var(--ph-danger-ink)]" onClick={() => appsQ.refetch()}>{t.refresh}</button>}
          <button
            type="button"
            aria-label={t.searchShort}
            onClick={() => { setMenuOpen(false); setSearchOpen(true); }}
            className="console-search flex h-8 w-full items-center justify-between rounded-lg border border-[var(--ph-border)] bg-white px-2.5 text-xs text-[var(--ph-ink-muted)] shadow-[0_1px_1px_rgba(16,24,40,0.02)] hover:border-[var(--ph-border-strong)] cursor-pointer transition-colors"
          >
            <span className="flex items-center gap-1.5 truncate">
              <Search className="h-3.5 w-3.5 shrink-0 text-[var(--ph-ink-faint)]" />
              <span className="truncate">{t.searchShort}</span>
            </span>
            <kbd className="rounded border border-[var(--ph-border)] bg-[var(--ph-surface-muted)] px-1 font-mono-num text-[10px]">
              ⌘K
            </kbd>
          </button>
        </div>

        {/* 3-Group · 10-Domain Orthogonal Navigation */}
        {devMode && <div className="mx-4 mb-2 rounded-md bg-[var(--ph-warn-bg)] px-3 py-2 text-xs font-medium text-[var(--ph-warn-ink)]">{t.simulation}</div>}
        <nav id="console-nav" className="flex-1 space-y-5 overflow-y-auto px-3 py-2">
          {groups.map((grp) => (
            <div key={grp.title}>
              <div className="mb-1 px-2.5 text-[10.5px] font-semibold uppercase tracking-wider text-[var(--ph-ink-faint)]">
                {grp.title}
              </div>
              <div className="space-y-0.5">
                {grp.items.map((item) => {
                  const Icon = item.icon;
                  return (
                    <NavLink
                      key={item.to}
                      onClick={() => setMenuOpen(false)}
                      to={item.to}
                      end={item.end}
                      className={({ isActive }) =>
                        cn(
                          "group flex items-center justify-between rounded-lg px-2.5 py-1.5 text-[13px] font-medium transition-colors",
                          isActive
                            ? "bg-white text-[var(--ph-ink)] shadow-[0_1px_2px_rgba(16,24,40,0.05)] ring-1 ring-[var(--ph-border)]"
                            : "text-[var(--ph-ink-secondary)] hover:bg-[#eef0f4] hover:text-[var(--ph-ink)]",
                        )
                      }
                    >
                      <span className="flex items-center gap-2.5 truncate">
                        <Icon className="h-4 w-4 shrink-0 opacity-75" />
                        <span className="truncate">{item.label}</span>
                      </span>
                      {item.badge > 0 && (
                        <span
                          className={cn(
                            "rounded-full px-1.5 py-0.2 font-mono-num text-[10.5px] font-semibold",
                            item.tone === "warn" && "bg-[var(--ph-warn-bg)] text-[var(--ph-warn-ink)]",
                            item.tone === "danger" && "bg-[var(--ph-danger-bg)] text-[var(--ph-danger-ink)]",
                          )}
                        >
                          {item.badge}
                        </span>
                      )}
                    </NavLink>
                  );
                })}
              </div>
            </div>
          ))}
        </nav>

        <div className="console-account space-y-2 border-t border-[var(--ph-border)] p-3">
          <div className="flex items-center justify-between gap-2 px-1">
            <div className="min-w-0">
              <div className="truncate text-xs font-medium text-[var(--ph-ink)]">{email || "operator"}</div>
              <div className="font-mono-num text-[10px] text-[var(--ph-ink-faint)]">{mode}</div>
            </div>
            <button
              type="button"
              onClick={() => setLocale(locale === "en" ? "zh-CN" : "en")}
              className="shrink-0 rounded-md border border-[var(--ph-border)] bg-white px-2 py-0.5 text-[11px] font-medium text-[var(--ph-ink-secondary)] hover:border-[var(--ph-border-strong)] cursor-pointer"
            >
              {locale === "en" ? "中文" : "EN"}
            </button>
          </div>
          {mode === "local_totp" && (
            <button
              type="button"
              onClick={onSignOut}
              className="flex w-full items-center gap-2 rounded-lg px-2 py-1.5 text-xs font-medium text-[var(--ph-ink-muted)] hover:bg-[#eef0f4] hover:text-[var(--ph-ink)] cursor-pointer"
            >
              <LogOut className="h-3.5 w-3.5" />
              <span>{t.signOut}</span>
            </button>
          )}
        </div>
      </aside>

      <main className="min-w-0 flex-1 bg-[var(--ph-surface)]" onClick={() => menuOpen && setMenuOpen(false)}>
        <div className="mx-auto max-w-[1200px] px-6 py-7 sm:px-8">
          <React.Suspense fallback={<div role="status" className="h-6 w-6 animate-spin rounded-full border-2 border-[var(--ph-ink)] border-t-transparent" />}>
          <Routes>
            <Route path="/" element={overviewQ.isError ? <QueryFailure query={overviewQ} /> : <OverviewPage key={appId} data={ov} refreshing={overviewQ.isFetching} refresh={() => overviewQ.refetch()} />} />
            <Route path="/transfers" element={<TransfersPage key={appId} />} />
            <Route path="/orders" element={<OrdersPage key={appId} />} />
            <Route path="/accounts" element={<AccountsPage key={appId} />} />
            <Route path="/links" element={<LinksPage key={appId} />} />
            <Route path="/compliance" element={<Navigate to="/compliance/reviews" replace />} />
            <Route path="/compliance/:tab" element={<CompliancePage key={appId} overview={ov} />} />
            <Route path="/treasury/:tab?" element={<TreasuryPage key={appId} />} />
            <Route path="/apps" element={<AppsPage />} />
            <Route path="/webhooks" element={<WebhooksPage key={appId} />} />
            <Route path="/system/:tab?" element={<SystemPage />} />
            <Route path="*" element={<Navigate to="/" replace />} />
          </Routes>
          </React.Suspense>
        </div>
      </main>

      <CommandSearch key={appId} open={searchOpen} onOpenChange={setSearchOpen} />
    </div>
    </ApplicationScope.Provider>
  );
}

function AdminAppRoot() {
  const authQ = useQuery({
    queryKey: ["admin-auth-me"],
    queryFn: async () => {
      const r = await fetch("/admin/v1/auth/me", { credentials: "include" });
      if (!r.ok && r.status !== 401) throw new Error("session_unavailable");
      const data = (await r.json()) as {
        authenticated?: boolean;
        email?: string;
        mode?: string;
        totp_required?: boolean;
        dev_mode?: boolean;
      };
      return {
        authenticated: Boolean(r.ok && data.authenticated),
        email: data.email ?? "",
        mode: data.mode ?? "local_totp",
        totpRequired: Boolean(data.totp_required),
        devMode: Boolean(data.dev_mode),
      };
    },
    retry: false,
  });

  async function onSignOut() {
    await fetch("/admin/v1/auth/logout", { method: "POST", credentials: "include" });
    queryClient.clear();
    await authQ.refetch();
  }

  if (authQ.isLoading) {
    return (
      <div className="flex min-h-screen items-center justify-center bg-[var(--ph-shell)]">
        <div className="h-6 w-6 animate-spin rounded-full border-2 border-[var(--ph-ink)] border-t-transparent" />
      </div>
    );
  }

  if (authQ.isError) return <QueryFailure query={authQ} />;
  if (!authQ.data?.authenticated) {
    return (
      <LoginScreen
        totpRequired={Boolean(authQ.data?.totpRequired)}
        devMode={Boolean(authQ.data?.devMode)}
        onLoggedIn={() => authQ.refetch()}
      />
    );
  }

  return (
    <ConsoleLayout
      devMode={authQ.data.devMode}
      email={authQ.data.email}
      mode={authQ.data.mode}
      onSignOut={onSignOut}
    />
  );
}

export function App() {
  return (
    <QueryClientProvider client={queryClient}>
      <AdminI18nProvider>
        <ToastProvider>
          <BrowserRouter>
            <AdminAppRoot />
          </BrowserRouter>
        </ToastProvider>
      </AdminI18nProvider>
    </QueryClientProvider>
  );
}
