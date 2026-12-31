import React from "react";
import { BrowserRouter, Route, Routes, useNavigate, useParams, useSearchParams } from "react-router";
import { QueryClient, QueryClientProvider, useQuery } from "@tanstack/react-query";
import { Check, CheckCircle2, Clock, Copy, ExternalLink, Search, ShieldCheck, Wallet } from "lucide-react";
import {
  Badge,
  Button,
  Card,
  ChainIcon,
  Modal,
  MoneyAmount,
  PayHexMark,
  QrCode,
  TokenIcon,
  cn,
  copyToClipboard,
} from "@payhex/ui";
import { createPublicClient, shortHash } from "@payhex/shared";
import { type Locale, detectInitialLocale, useDict } from "./i18n";

const api = createPublicClient("");
const queryClient = new QueryClient();

function decimalToRawUnits(amountStr: string, decimals: number): string {
  const cleaned = amountStr.trim();
  if (!/^\d+(\.\d+)?$/.test(cleaned)) return "0";
  const [whole, frac = ""] = cleaned.split(".");
  const padded = frac.slice(0, decimals).padEnd(decimals, "0");
  return (BigInt(whole) * 10n ** BigInt(decimals) + BigInt(padded || "0")).toString();
}

function buildWalletPayURI(
  chainId: number,
  tokenContract: string,
  toAddress: string,
  amountStr: string,
  decimals: number,
): string {
  const units = decimalToRawUnits(amountStr, decimals);
  return `ethereum:${tokenContract}@${chainId}/transfer?address=${toAddress}&uint256=${units}`;
}

function formatCountdown(msLeft: number): string {
  if (msLeft <= 0) return "00:00";
  const totalSec = Math.floor(msLeft / 1000);
  const h = Math.floor(totalSec / 3600);
  const m = Math.floor((totalSec % 3600) / 60);
  const s = totalSec % 60;
  const pad = (n: number) => String(n).padStart(2, "0");
  return h > 0 ? `${pad(h)}:${pad(m)}:${pad(s)}` : `${pad(m)}:${pad(s)}`;
}

function LangSwitcher({ locale, setLocale }: { locale: Locale; setLocale: (l: Locale) => void }) {
  return (
    <div className="inline-flex rounded-lg border border-[var(--ph-border)] bg-[var(--ph-surface-muted)] p-0.5 text-[11px]">
      {(["en", "zh-CN", "zh-TW"] as Locale[]).map((l) => (
        <button
          key={l}
          type="button"
          onClick={() => setLocale(l)}
          className={cn(
            "rounded-md px-2 py-0.5 font-medium cursor-pointer transition-colors",
            locale === l
              ? "bg-white text-[var(--ph-ink)] shadow-xs"
              : "text-[var(--ph-ink-muted)] hover:text-[var(--ph-ink)]",
          )}
        >
          {l === "en" ? "EN" : l === "zh-CN" ? "简" : "繁"}
        </button>
      ))}
    </div>
  );
}

function StepProgress({ step, labels }: { step: 1 | 2 | 3; labels: [string, string, string] }) {
  return (
    <div className="flex items-center gap-2 border-b border-[var(--ph-border)] bg-[var(--ph-surface)] px-5 py-2.5">
      {labels.map((label, idx) => {
        const num = (idx + 1) as 1 | 2 | 3;
        const done = step > num || (step === 3 && num === 3);
        const current = step === num && step !== 3;
        return (
          <React.Fragment key={label}>
            <div className="flex items-center gap-1.5">
              <span
                className={cn(
                  "flex h-4 w-4 items-center justify-center rounded-full text-[10px] font-semibold font-mono-num",
                  done && "bg-[var(--ph-ok-dot)] text-white",
                  current && "bg-[var(--ph-ink)] text-white",
                  !done && !current && "border border-[var(--ph-border-strong)] text-[var(--ph-ink-muted)]",
                )}
              >
                {done ? <Check className="h-2.5 w-2.5" /> : num}
              </span>
              <span
                className={cn(
                  "text-[11px] font-medium whitespace-nowrap",
                  done || current ? "text-[var(--ph-ink)]" : "text-[var(--ph-ink-muted)]",
                )}
              >
                {label}
              </span>
            </div>
            {idx < 2 && (
              <div className={cn("h-px flex-1", step > num ? "bg-[var(--ph-ok-dot)]" : "bg-[var(--ph-border)]")} />
            )}
          </React.Fragment>
        );
      })}
    </div>
  );
}

function CheckoutPage({ locale, setLocale }: { locale: Locale; setLocale: (l: Locale) => void }) {
  const { token = "" } = useParams();
  const [searchParams] = useSearchParams();
  const embed = searchParams.get("embed") === "1";
  const t = useDict(locale);

  const [selectedChain, setSelectedChain] = React.useState<string>("");
  const [selectedToken, setSelectedToken] = React.useState<string>("");
  const [txModalOpen, setTxModalOpen] = React.useState(false);
  const [sentChain, setSentChain] = React.useState("");
  const [txHash, setTxHash] = React.useState("");
  const [txMsg, setTxMsg] = React.useState<string>("");
  const [checking, setChecking] = React.useState(false);
  const [copiedAmt, setCopiedAmt] = React.useState(false);
  const [copiedAddr, setCopiedAddr] = React.useState(false);
  const [nowMs, setNowMs] = React.useState<number>(() => Date.now());

  const query = useQuery({
    queryKey: ["checkout", token],
    queryFn: async () => {
      const { data, error, response } = await api.GET("/public/v1/checkout/{token}", {
        params: { path: { token } },
      });
      if (error || !data) throw new Error(response.status === 404 ? "not_found" : "unavailable");
      return data;
    },
    refetchInterval: (q) =>
      q.state.data?.status === "paid" || (q.state.data?.status === "closed" && !q.state.data.pending_transfers?.length)
        ? false
        : 4000,
    retry: false,
  });

  const checkout = query.data;

  React.useEffect(() => {
    if (!checkout || checkout.status !== "open") return;
    const id = window.setInterval(() => setNowMs(Date.now()), 1000);
    return () => window.clearInterval(id);
  }, [checkout?.status]);

  React.useEffect(() => {
    if (!checkout?.chains?.length || selectedChain) return;
    const rec = checkout.chains.find((c) => c.recommended) ?? checkout.chains[0];
    setSelectedChain(rec.code);
    if (rec.tokens?.[0]) setSelectedToken(rec.tokens[0].symbol);
  }, [checkout, selectedChain]);

  React.useEffect(() => {
    if (checkout?.status === "paid" && checkout.redirect_url && !embed) {
      const timer = window.setTimeout(() => {
        window.location.href = checkout.redirect_url!;
      }, 3000);
      return () => window.clearTimeout(timer);
    }
  }, [checkout?.status, checkout?.redirect_url, embed]);

  if (query.isLoading) {
    return (
      <div className="flex min-h-screen items-center justify-center p-4">
        <div className="h-6 w-6 animate-spin rounded-full border-2 border-[var(--ph-ink)] border-t-transparent" />
      </div>
    );
  }
  if (!checkout) {
    return (
      <div className="flex min-h-screen items-center justify-center p-4">
        <Card className="w-full max-w-sm p-8 text-center">
          {query.error?.message === "not_found" ? (
            <p className="text-sm text-[var(--ph-ink-muted)]">{t.notFound}</p>
          ) : (
            <div role="alert" className="space-y-3">
              <h1 className="text-lg font-semibold">{t.unavailableTitle}</h1>
              <p className="text-sm text-[var(--ph-ink-muted)]">{t.unavailableSub}</p>
              <Button variant="secondary" disabled={query.isFetching} onClick={() => query.refetch()}>{t.retry}</Button>
            </div>
          )}
        </Card>
      </div>
    );
  }

  const refreshFailed = query.isError;
  const activeChain = checkout.chains?.find((c) => c.code === selectedChain) ?? checkout.chains?.[0];
  const activeTokens = activeChain?.tokens ?? [];
  const activeTokenObj = activeTokens.find((tk) => tk.symbol === selectedToken) ?? activeTokens[0];
  const activeSym = activeTokenObj?.symbol ?? "USDT";
  const expiresMs = checkout.expires_at ? Date.parse(checkout.expires_at) : 0;
  const remainingMs = expiresMs > 0 ? Math.max(expiresMs - nowMs, 0) : 0;
  const isExpired = checkout.expired || (checkout.status === "open" && expiresMs > 0 && remainingMs <= 0);
  const isPartialPaid = Number(checkout.paid_usd) > 0 && checkout.status === "open";
  const hasPending = Boolean(checkout.pending_transfers && checkout.pending_transfers.length > 0);
  // Hide payment address/QR whenever live status refresh failed so buyers never pay a potentially stale address.
  const canPay =
    !refreshFailed &&
    checkout.status === "open" &&
    !isExpired &&
    !hasPending &&
    Boolean(checkout.address && activeChain && activeTokenObj);
  const currentStep: 1 | 2 | 3 = checkout.status === "paid" ? 3 : hasPending ? 2 : activeChain ? 2 : 1;

  const payURI =
    canPay && !checkout.simulation && activeChain && activeTokenObj && checkout.address
      ? buildWalletPayURI(
          activeChain.chain_id,
          activeTokenObj.contract,
          checkout.address,
          checkout.remaining_usd,
          activeTokenObj.decimals,
        )
      : "";

  async function onCopyAmount() {
    if (!checkout) return;
    if (await copyToClipboard(checkout.remaining_usd)) {
      setCopiedAmt(true);
      window.setTimeout(() => setCopiedAmt(false), 1500);
    }
  }

  async function onCopyAddress() {
    if (!checkout?.address) return;
    if (await copyToClipboard(checkout.address)) {
      setCopiedAddr(true);
      window.setTimeout(() => setCopiedAddr(false), 1500);
    }
  }

  async function onCheckTx(e: React.FormEvent) {
    e.preventDefault();
    if (!sentChain) return;
    setChecking(true);
    setTxMsg("");
    try {
      const { error, response } = await api.POST("/public/v1/checkout/{token}/check-tx", {
        params: { path: { token } },
        body: { chain: sentChain, tx_hash: txHash.trim() },
      });
      if (error) {
        setTxMsg([400, 404, 422].includes(response.status) ? t.checkTxNotFound : t.checkTxUnavailable);
      } else {
        setTxMsg(t.checkTxUpdated);
        setTxHash("");
        await query.refetch();
      }
    } catch {
      setTxMsg(t.checkTxUnavailable);
    } finally {
      setChecking(false);
    }
  }

  return (
    <div
      className={cn("min-h-screen flex flex-col items-center justify-center", embed ? "bg-white p-1" : "p-4 sm:p-6")}
    >
      <Card className={cn("w-full max-w-[448px] overflow-hidden", embed && "border-0 shadow-none")}>
        {/* Brand Header */}
        <div className="flex items-center justify-between border-b border-[var(--ph-border)] px-5 py-3.5">
          <div className="flex min-w-0 items-center gap-2.5">
            {checkout.brand_logo_url ? (
              <img
                src={checkout.brand_logo_url}
                alt={checkout.brand_name}
                className="h-6 w-6 rounded-md object-cover"
              />
            ) : (
              <PayHexMark className="h-6 w-6" />
            )}
            <span className="truncate text-[13px] font-semibold text-[var(--ph-ink)]">{checkout.brand_name}</span>
          </div>
          <LangSwitcher locale={locale} setLocale={setLocale} />
        </div>

        {checkout.simulation && (
          <p role="status" className="bg-[var(--ph-warn-bg)] px-5 py-2 text-xs font-semibold text-[var(--ph-warn-ink)]">
            {t.simulation}
          </p>
        )}
        {(canPay || hasPending || checkout.status === "paid") && (
          <StepProgress step={currentStep} labels={[t.stepNav1, t.stepNav2, t.stepNav3]} />
        )}

        {/* Amount Hero */}
        <div className="border-b border-[var(--ph-border)] bg-[var(--ph-surface-muted)] px-5 py-4">
          <div className="flex items-center justify-between gap-2">
            <span className="text-xs font-medium text-[var(--ph-ink-muted)]">
              {checkout.status === "paid"
                ? t.paidTotal
                : !canPay
                  ? t.orderTotal
                  : isPartialPaid
                    ? t.remaining
                    : t.amountDue}
            </span>
            {canPay && expiresMs > 0 ? (
              <Badge tone={remainingMs < 10 * 60 * 1000 ? "warn" : "neutral"} dot className="font-mono-num">
                {t.expiresIn} {formatCountdown(remainingMs)}
              </Badge>
            ) : (
              <span className="font-mono-num text-[11px] text-[var(--ph-ink-muted)]">{checkout.order_id}</span>
            )}
          </div>

          <button
            type="button"
            disabled={!canPay}
            onClick={onCopyAmount}
            title={canPay ? t.clickToCopy : undefined}
            className={cn(
              "mt-2 flex w-full items-center justify-between rounded-lg border px-3 py-2.5 text-left transition-colors",
              canPay
                ? "border-[var(--ph-border)] bg-white hover:border-[var(--ph-border-strong)] cursor-pointer"
                : "border-transparent bg-transparent px-0 py-0 cursor-default",
            )}
          >
            <div className="flex items-baseline gap-2">
              <MoneyAmount
                amountStr={
                  canPay ? checkout.remaining_usd : checkout.status === "paid" ? checkout.paid_usd : checkout.amount_usd
                }
                prefix=""
                className="text-[26px] font-semibold tracking-tight text-[var(--ph-ink)]"
              />
              <span className="inline-flex items-center gap-1 text-xs font-semibold text-[var(--ph-ink-secondary)]">
                {canPay && <TokenIcon symbol={activeSym} className="h-3.5 w-3.5" />}
                {canPay ? activeSym : "USD"}
              </span>
            </div>
            {canPay && (
              <span className="inline-flex items-center gap-1 text-xs font-medium text-[var(--ph-ink-muted)]">
                {copiedAmt ? (
                  <>
                    <Check className="h-3.5 w-3.5 text-[var(--ph-ok-ink)]" />
                    <span className="text-[var(--ph-ok-ink)]">{t.copied}</span>
                  </>
                ) : (
                  <>
                    <Copy className="h-3.5 w-3.5" />
                    <span>{t.copyAmt}</span>
                  </>
                )}
              </span>
            )}
          </button>

          {isPartialPaid && (
            <div className="mt-2.5 rounded-lg border border-[#fedf89] bg-[var(--ph-warn-bg)] px-3 py-2 text-xs text-[var(--ph-warn-ink)]">
              <div className="font-medium">{canPay ? t.partialBannerTitle : t.paidTotal}</div>
              <div className="mt-0.5 font-mono-num">
                {t.paidTotal}: ${checkout.paid_usd} / ${checkout.amount_usd}
              </div>
            </div>
          )}
          {canPay && <p className="mt-2 text-[11px] leading-relaxed text-[var(--ph-ink-muted)]">{t.exchangeFeeTip}</p>}
        </div>

        <div className="space-y-4 p-5">
          {checkout.status === "paid" ? (
            <div className="space-y-4 py-6 text-center">
              <div className="mx-auto flex h-12 w-12 items-center justify-center rounded-full bg-[var(--ph-ok-bg)] text-[var(--ph-ok-dot)]">
                <CheckCircle2 className="h-7 w-7" />
              </div>
              <div>
                <h2 className="text-base font-semibold text-[var(--ph-ink)]">{t.paidTitle}</h2>
                <p className="mt-1 text-xs text-[var(--ph-ink-muted)]">{t.paidSub}</p>
              </div>
              {checkout.redirect_url && (
                <a
                  href={checkout.redirect_url}
                  target={embed ? "_top" : undefined}
                  rel={embed ? "noopener noreferrer" : undefined}
                  className="inline-block"
                >
                  <Button variant="primary">
                    <span>{t.returnBtn}</span>
                    <ExternalLink className="h-3.5 w-3.5" />
                  </Button>
                </a>
              )}
            </div>
          ) : (
            <>
              {refreshFailed && (
                <div
                  role="alert"
                  className="flex items-start justify-between gap-3 rounded-lg border border-[#fedf89] bg-[var(--ph-warn-bg)] px-3.5 py-2.5 text-xs text-[var(--ph-warn-ink)]"
                >
                  <div>
                    <p className="font-semibold">{t.refreshFailedTitle}</p>
                    <p className="mt-0.5 leading-relaxed">{t.refreshFailedSub}</p>
                  </div>
                  <Button
                    type="button"
                    variant="secondary"
                    size="xs"
                    disabled={query.isFetching}
                    onClick={() => query.refetch()}
                  >
                    {t.retry}
                  </Button>
                </div>
              )}

              {!refreshFailed && !canPay && !hasPending && (
                <div className="rounded-lg border border-[#fedf89] bg-[var(--ph-warn-bg)] px-3.5 py-2.5 text-xs text-[var(--ph-warn-ink)]">
                  <p className="font-semibold">
                    {isExpired ? t.expiredTitle : checkout.status === "closed" ? t.closedTitle : t.unavailableTitle}
                  </p>
                  <p className="mt-0.5">{t.unavailableSub}</p>
                </div>
              )}

              {hasPending && (
                <div className="rounded-lg border border-[#b2ddff] bg-[var(--ph-info-bg)] p-3 text-xs">
                  <div className="flex items-center gap-1.5 font-medium text-[var(--ph-info-ink)]">
                    <Clock className="h-3.5 w-3.5" />
                    <span>{t.confirming}</span>
                  </div>
                  <div className="mt-2 space-y-1">
                    {checkout.pending_transfers!.map((p) => (
                      <div
                        key={[p.chain_code, p.tx_hash, p.log_index].join("-")}
                        className="flex items-center justify-between text-[var(--ph-ink)]"
                      >
                        <span className="font-mono-num text-[11px]">
                          {p.chain_code.toUpperCase()} · {shortHash(p.tx_hash, 8, 6)}
                        </span>
                        <Badge tone="info" dot className="font-mono-num">
                          {p.confirmations} / {p.min_confirmations}
                        </Badge>
                      </div>
                    ))}
                  </div>
                </div>
              )}

              {canPay && (
                <>
                  <div>
                    <p className="mb-2 text-[11px] font-semibold uppercase tracking-wide text-[var(--ph-ink-muted)]">
                      {t.step1}
                    </p>
                    <div className="grid grid-cols-2 gap-2">
                      {(checkout.chains ?? []).map((ch) => {
                        const active = ch.code === activeChain?.code;
                        return (
                          <button
                            key={ch.code}
                            type="button"
                            onClick={() => {
                              setSelectedChain(ch.code);
                              if (ch.tokens?.[0]) setSelectedToken(ch.tokens[0].symbol);
                            }}
                            className={cn(
                              "flex items-center gap-2.5 rounded-lg border p-2.5 text-left transition-colors cursor-pointer",
                              active
                                ? "border-[var(--ph-primary)] bg-[var(--ph-primary-soft)]/50 ring-1 ring-[var(--ph-primary)]/20"
                                : "border-[var(--ph-border)] bg-white hover:border-[var(--ph-border-strong)]",
                            )}
                          >
                            <ChainIcon chain={ch.code} className="h-6 w-6" />
                            <div className="min-w-0 flex-1">
                              <div className="flex items-center gap-1">
                                <span className="truncate text-xs font-semibold text-[var(--ph-ink)]">
                                  {ch.network_standard}
                                </span>
                                {ch.recommended && (
                                  <Badge tone="ok" className="px-1.5 py-0 text-[10px]">
                                    {t.recommendedShort}
                                  </Badge>
                                )}
                              </div>
                              <p className="truncate text-[11px] text-[var(--ph-ink-muted)]">{ch.display_name}</p>
                            </div>
                          </button>
                        );
                      })}
                    </div>
                    {activeTokens.length > 1 && (
                      <div className="mt-2 flex gap-1.5">
                        {activeTokens.map((tk) => {
                          const active = activeSym === tk.symbol;
                          return (
                            <button
                              key={tk.symbol}
                              type="button"
                              onClick={() => setSelectedToken(tk.symbol)}
                              className={cn(
                                "inline-flex items-center gap-1.5 rounded-lg border px-2.5 py-1 text-xs font-medium cursor-pointer transition-colors",
                                active
                                  ? "border-[var(--ph-ink)] bg-[var(--ph-ink)] text-white"
                                  : "border-[var(--ph-border)] bg-white text-[var(--ph-ink-secondary)] hover:border-[var(--ph-border-strong)]",
                              )}
                            >
                              <TokenIcon symbol={tk.symbol} className="h-3.5 w-3.5" />
                              <span>{tk.symbol}</span>
                            </button>
                          );
                        })}
                      </div>
                    )}
                  </div>

                  <div>
                    <div className="mb-2 flex items-center justify-between">
                      <p className="text-[11px] font-semibold uppercase tracking-wide text-[var(--ph-ink-muted)]">
                        {t.step2}
                      </p>
                      <Badge tone="neutral">{activeChain?.exchange_network_hint}</Badge>
                    </div>
                    <div className="flex flex-col items-center rounded-xl border border-[var(--ph-border)] bg-[var(--ph-surface-muted)] p-4">
                      <button
                        type="button"
                        onClick={onCopyAddress}
                        title={t.clickToCopy}
                        className="flex w-full items-center justify-between gap-2 rounded-lg border border-[var(--ph-border)] bg-white px-3 py-2 text-left hover:border-[var(--ph-border-strong)] cursor-pointer transition-colors"
                      >
                        <span className="break-all font-mono-num text-[11.5px] leading-relaxed text-[var(--ph-ink)]">
                          {checkout.address}
                        </span>
                        <span className="shrink-0 text-[var(--ph-ink-muted)]">
                          {copiedAddr ? (
                            <Check className="h-4 w-4 text-[var(--ph-ok-ink)]" />
                          ) : (
                            <Copy className="h-4 w-4" />
                          )}
                        </span>
                      </button>
                      <div className="mt-2.5 flex w-full items-center gap-2">
                        <Button type="button" variant="primary" size="sm" className="flex-1" onClick={onCopyAddress}>
                          {copiedAddr ? <Check className="h-3.5 w-3.5" /> : <Copy className="h-3.5 w-3.5" />}
                          <span>{copiedAddr ? t.copied : t.copyAddr}</span>
                        </Button>
                        {payURI && (
                          <a
                            href={payURI}
                            className="inline-flex h-8 flex-1 items-center justify-center gap-1.5 rounded-lg border border-[var(--ph-border)] bg-white px-3 text-xs font-medium text-[var(--ph-ink)] hover:bg-[var(--ph-surface-hover)] transition-colors"
                          >
                            <Wallet className="h-3.5 w-3.5 text-[var(--ph-primary)]" />
                            <span>{t.openWallet}</span>
                          </a>
                        )}
                      </div>
                      {!checkout.simulation && (
                        <div className="mt-4 rounded-lg bg-white p-2">
                          <QrCode value={checkout.address} size={144} />
                        </div>
                      )}
                    </div>
                    <p className="mt-2 text-[11px] leading-relaxed text-[var(--ph-ink-muted)]">
                      {checkout.simulation ? t.simulation : t.warning}
                    </p>
                  </div>
                </>
              )}

              {/* Footer */}
              <div className="flex items-center justify-between border-t border-[var(--ph-border)] pt-3">
                <span className="inline-flex items-center gap-1.5 text-xs text-[var(--ph-ink-muted)]">
                  {canPay && (
                    <>
                      <ShieldCheck className="h-3.5 w-3.5 text-[var(--ph-ok-dot)]" />
                      <span>{activeChain?.estimated_arrival}</span>
                    </>
                  )}
                </span>
                <button
                  type="button"
                  onClick={() => {
                    setSentChain(checkout.pending_transfers?.[0]?.chain_code ?? activeChain?.code ?? "");
                    setTxMsg("");
                    setTxModalOpen(true);
                  }}
                  className="inline-flex items-center gap-1 text-xs font-medium text-[var(--ph-primary)] hover:underline cursor-pointer"
                >
                  <Search className="h-3.5 w-3.5" />
                  <span>{t.checkTxBtn}</span>
                </button>
              </div>
            </>
          )}
        </div>
      </Card>
      {!embed && <p className="mt-3 text-[11px] text-[var(--ph-ink-faint)]">{t.poweredBy}</p>}

      <Modal open={txModalOpen} onOpenChange={setTxModalOpen} title={t.checkTxTitle} size="sm">
        <form onSubmit={onCheckTx} className="space-y-3.5">
          <label className="block text-xs font-medium text-[var(--ph-ink-secondary)]">
            {t.sentNetwork}
            <select
              required
              className="mt-1 block w-full rounded-lg border border-[var(--ph-border)] bg-white p-2 text-sm"
              value={sentChain}
              onChange={(e) => setSentChain(e.target.value)}
            >
              <option value="" disabled>
                —
              </option>
              <option value="bsc">BNB Smart Chain</option>
              <option value="arbitrum">Arbitrum One</option>
              <option value="base">Base</option>
              <option value="polygon">Polygon PoS</option>
            </select>
          </label>
          <input
            value={txHash}
            onChange={(e) => setTxHash(e.target.value)}
            placeholder={t.checkTxPlaceholder}
            required
            className="w-full rounded-lg border border-[var(--ph-border)] bg-[var(--ph-surface-muted)] px-3 py-2 font-mono-num text-xs outline-none focus:border-[var(--ph-primary)] focus:bg-white"
          />
          {txMsg && <p className="text-xs text-[var(--ph-ink-secondary)]">{txMsg}</p>}
          <div className="flex justify-end gap-2">
            <Button type="button" variant="secondary" size="sm" onClick={() => setTxModalOpen(false)}>
              {t.cancel}
            </Button>
            <Button type="submit" size="sm" disabled={checking}>
              {checking ? t.checking : t.submitCheck}
            </Button>
          </div>
        </form>
      </Modal>
    </div>
  );
}

function PaymentLinkPage({ locale, setLocale }: { locale: Locale; setLocale: (l: Locale) => void }) {
  const { slug = "" } = useParams();
  const navigate = useNavigate();
  const t = useDict(locale);

  const [amount, setAmount] = React.useState("");
  const [email, setEmail] = React.useState("");
  const [note, setNote] = React.useState("");
  const [errMsg, setErrMsg] = React.useState("");
  const [submitting, setSubmitting] = React.useState(false);

  const query = useQuery({
    queryKey: ["link", slug],
    queryFn: async () => {
      const { data, error, response } = await api.GET("/public/v1/links/{slug}", {
        params: { path: { slug } },
      });
      if (error || !data) throw new Error(response.status === 404 ? "not_found" : "unavailable");
      return data;
    },
    retry: false,
  });

  if (query.isLoading) {
    return (
      <div className="flex min-h-screen items-center justify-center">
        <div className="h-6 w-6 animate-spin rounded-full border-2 border-[var(--ph-ink)] border-t-transparent" />
      </div>
    );
  }
  const lnk = query.data;
  if (query.isError || !lnk) {
    return (
      <div className="flex min-h-screen items-center justify-center p-4">
        <Card className="w-full max-w-sm p-8 text-center">
          {query.error?.message === "not_found" ? (
            <p className="text-sm text-[var(--ph-ink-muted)]">{t.notFound}</p>
          ) : (
            <div role="alert" className="space-y-3">
              <h1 className="text-lg font-semibold">{t.unavailableTitle}</h1>
              <p className="text-sm text-[var(--ph-ink-muted)]">{t.unavailableSub}</p>
              <Button variant="secondary" disabled={query.isFetching} onClick={() => query.refetch()}>{t.retry}</Button>
            </div>
          )}
        </Card>
      </div>
    );
  }

  async function onSubmit(e: React.FormEvent) {
    e.preventDefault();
    setSubmitting(true);
    setErrMsg("");
    try {
      const { data, error } = await api.POST("/public/v1/links/{slug}/orders", {
        params: { path: { slug } },
        body: {
          amount_usd: lnk?.fixed_amount ? undefined : amount.trim(),
          email: email.trim() || undefined,
          note: note.trim() || undefined,
        },
      });
      if (error || !data) {
        setErrMsg(t.createOrderFailed);
        return;
      }
      navigate(`/pay/${data.public_token}`);
    } catch {
      setErrMsg(t.createOrderFailed);
    } finally {
      setSubmitting(false);
    }
  }

  return (
    <div className="flex min-h-screen flex-col items-center justify-center p-4">
      <Card className="w-full max-w-[420px] overflow-hidden">
        <div className="flex items-center justify-between border-b border-[var(--ph-border)] px-5 py-3.5">
          <div className="flex items-center gap-2.5">
            <PayHexMark className="h-6 w-6" />
            <span className="text-[13px] font-semibold">{lnk.brand_name}</span>
          </div>
          <LangSwitcher locale={locale} setLocale={setLocale} />
        </div>
        {lnk.simulation && (
          <p role="status" className="bg-[var(--ph-warn-bg)] px-5 py-2 text-xs font-semibold text-[var(--ph-warn-ink)]">
            {t.simulation}
          </p>
        )}
        <form onSubmit={onSubmit} className="space-y-4 p-5">
          <div>
            <h1 className="text-base font-semibold text-[var(--ph-ink)]">{lnk.title}</h1>
            {lnk.description && (
              <p className="mt-1 text-xs leading-relaxed text-[var(--ph-ink-muted)]">{lnk.description}</p>
            )}
          </div>
          {lnk.fixed_amount ? (
            <div className="rounded-lg border border-[var(--ph-border)] bg-[var(--ph-surface-muted)] px-3.5 py-3">
              <span className="text-[11px] font-medium text-[var(--ph-ink-muted)]">{t.amountDue}</span>
              <div className="mt-0.5">
                <MoneyAmount
                  amountStr={lnk.amount_usd}
                  suffix="USD"
                  className="text-2xl font-semibold text-[var(--ph-ink)]"
                />
              </div>
            </div>
          ) : (
            <div>
              <label className="mb-1 block text-xs font-medium text-[var(--ph-ink-secondary)]">{t.customAmount}</label>
              <input
                value={amount}
                onChange={(e) => setAmount(e.target.value)}
                placeholder="20.00"
                required
                className="w-full rounded-lg border border-[var(--ph-border)] px-3 py-2 font-mono-num text-sm outline-none focus:border-[var(--ph-primary)]"
              />
            </div>
          )}
          {lnk.collect_email && (
            <div>
              <label className="mb-1 block text-xs font-medium text-[var(--ph-ink-secondary)]">{t.emailLabel}</label>
              <input
                type="email"
                value={email}
                onChange={(e) => setEmail(e.target.value)}
                required
                className="w-full rounded-lg border border-[var(--ph-border)] px-3 py-2 text-sm outline-none focus:border-[var(--ph-primary)]"
              />
            </div>
          )}
          {lnk.collect_note && (
            <div>
              <label className="mb-1 block text-xs font-medium text-[var(--ph-ink-secondary)]">{t.noteLabel}</label>
              <input
                value={note}
                onChange={(e) => setNote(e.target.value)}
                className="w-full rounded-lg border border-[var(--ph-border)] px-3 py-2 text-sm outline-none focus:border-[var(--ph-primary)]"
              />
            </div>
          )}
          {errMsg && <p className="text-xs text-[var(--ph-danger-ink)]">{errMsg}</p>}
          <Button type="submit" className="w-full" disabled={submitting}>
            {t.continuePay}
          </Button>
        </form>
      </Card>
    </div>
  );
}

export function App() {
  const [locale, setLocale] = React.useState<Locale>(detectInitialLocale);
  return (
    <QueryClientProvider client={queryClient}>
      <BrowserRouter>
        <Routes>
          <Route path="/pay/:token" element={<CheckoutPage locale={locale} setLocale={setLocale} />} />
          <Route path="/l/:slug" element={<PaymentLinkPage locale={locale} setLocale={setLocale} />} />
          <Route
            path="*"
            element={
              <div className="flex min-h-screen items-center justify-center p-4">
                <Card className="p-8 text-center text-xs text-[var(--ph-ink-muted)]">PayHex Checkout</Card>
              </div>
            }
          />
        </Routes>
      </BrowserRouter>
    </QueryClientProvider>
  );
}
