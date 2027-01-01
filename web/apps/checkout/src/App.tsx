import React from "react";
import { BrowserRouter, Route, Routes, useLocation, useNavigate, useParams, useSearchParams } from "react-router";
import { QueryClient, QueryClientProvider, useQuery } from "@tanstack/react-query";
import {
  ArrowUpRight,
  Check,
  CheckCircle2,
  ChevronLeft,
  CircleAlert,
  Clock,
  Copy,
  Globe2,
  LoaderCircle,
  Maximize2,
  Wallet,
  WifiOff,
} from "lucide-react";
import {
  Button,
  ChainIcon,
  CheckoutIdentity,
  CheckoutRow,
  Modal,
  QrCode,
  TokenIcon,
  cn,
  copyToClipboard,
  logoSource,
  type CheckoutBrand,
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

type LanguageProps = { locale: Locale; setLocale: (l: Locale) => void };

function Sheet({
  locale,
  setLocale,
  brand,
  embed,
  children,
  back,
}: LanguageProps & {
  brand: CheckoutBrand & { simulation: boolean };
  embed: boolean;
  children: React.ReactNode;
  back?: () => void;
}) {
  const t = useDict(locale);
  const [icon, setIcon] = React.useState("");
  const title = brand.brand_name.trim() || t.checkout;
  const src = logoSource(brand.brand_logo_url);
  React.useEffect(() => {
    document.title = title;
    const link = document.querySelector<HTMLLinkElement>('link[rel="icon"]');
    if (!link) return;
    const letter = Array.from(title)[0];
    const safe = /^[\p{L}\p{N}]$/u.test(letter) ? letter.toUpperCase() : "•";
    const color = brand.brand_accent === "blue" ? "#06c" : brand.brand_accent === "indigo" ? "#5450ca" : "#191a1e";
    const svg = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 32 32"><rect fill="${color}" width="32" height="32" rx="8"/><text x="16" y="23" text-anchor="middle" font-family="sans-serif" font-size="20" fill="white">${safe}</text></svg>`;
    link.href = icon && src === icon ? icon : `data:image/svg+xml,${encodeURIComponent(svg)}`;
    return () => {
      document.title = t.checkout;
      link.href = "data:,";
    };
  }, [icon, src, title, brand.brand_accent, t.checkout]);
  return (
    <main className={cn("pay-stage", embed && "embedded")}>
      <section className="pay-sheet" data-accent={brand.brand_accent}>
        {back && (
          <button type="button" className="pay-back" aria-label={t.change} onClick={back}>
            <ChevronLeft size={22} />
          </button>
        )}
        <label className="pay-language">
          <Globe2 size={16} />
          {locale === "en" ? "EN" : locale === "zh-CN" ? "简" : "繁"}
          <select value={locale} aria-label={t.language} onChange={(e) => setLocale(e.target.value as Locale)}>
            <option value="en">English</option>
            <option value="zh-CN">简体中文</option>
            <option value="zh-TW">繁體中文</option>
          </select>
        </label>
        <CheckoutIdentity brand={brand} fallback={t.checkout} onLogo={setIcon} />
        {brand.simulation && (
          <p className="pay-notice" role="alert">
            {t.simulation}
          </p>
        )}
        {children}
      </section>
    </main>
  );
}

function Placeholder({
  locale,
  loading,
  missing,
  retry,
  busy,
  embed,
}: {
  locale: Locale;
  loading?: boolean;
  missing?: boolean;
  retry?: () => void;
  busy?: boolean;
  embed?: boolean;
}) {
  const t = useDict(locale);
  return (
    <main className={cn("pay-stage", embed && "embedded")}>
      {loading ? (
        <LoaderCircle className="animate-spin" role="status" aria-label={t.checkout} />
      ) : (
        <section role="alert" className="pay-sheet pay-status">
          <CircleAlert size={40} />
          <h1>{missing ? t.notFound : t.unavailableTitle}</h1>
          {!missing && (
            <>
              <p>{t.unavailableSub}</p>
              <button type="button" className="pay-action" disabled={busy} onClick={retry}>
                {t.retry}
              </button>
            </>
          )}
        </section>
      )}
    </main>
  );
}

// Keep one action and one tab stop. Observe its normal position so docking
// never changes the geometry used to decide whether it is visible.
function PaymentAction({ children, amount, network, onClick, embed }: {
  children: React.ReactNode; amount: string; network: string; onClick: () => void; embed: boolean;
}) {
  const anchor = React.useRef<HTMLDivElement>(null);
  const [dock, setDock] = React.useState(false);
  React.useEffect(() => {
    if (embed || !anchor.current || !("IntersectionObserver" in window)) return;
    const observer = new IntersectionObserver(([entry]) => setDock(entry.intersectionRatio < .95), { threshold: [.95] });
    observer.observe(anchor.current);
    return () => observer.disconnect();
  }, [embed]);
  return <div className="pay-anchor" ref={anchor}>
    <div className={cn("pay-control", dock && !embed && "is-docked")}>
      <div aria-hidden="true"><strong>{amount}</strong><small>{network}</small></div>
      <button type="button" className="pay-action" onClick={onClick}>{children}</button>
    </div>
  </div>;
}

function AddressCode({ address, route, locale }: { address: string; route: string; locale: Locale }) {
  const [open, setOpen] = React.useState(false);
  const t = useDict(locale);
  return <>
    <button className="pay-qr" type="button" aria-label={t.enlargeCode} onClick={() => setOpen(true)}>
      <QrCode value={address} size={150}/>
      <span><Maximize2 size={15}/><span className="qr-enlarge">{t.enlargeCode}</span><span className="qr-show">{t.showCode}</span></span>
    </button>
    <Modal closeLabel={t.close} open={open} onOpenChange={setOpen} title={route} size="sm">
      <div className="expanded-qr">
        <QrCode value={address} size={306}/>
        <code dir="ltr">{address}</code>
      </div>
    </Modal>
  </>;
}

function CheckoutPage({ locale, setLocale }: LanguageProps) {
  const { token = "" } = useParams();
  const [searchParams] = useSearchParams();
  const embed = searchParams.get("embed") === "1";
  const t = useDict(locale);

  const [confirmedRoute, setConfirmedRoute] = React.useState("");
  const [selectedChain, setSelectedChain] = React.useState<string>("");
  const [selectedToken, setSelectedToken] = React.useState<string>("");
  const [txModalOpen, setTxModalOpen] = React.useState(false);
  const [sentChain, setSentChain] = React.useState("");
  const [txHash, setTxHash] = React.useState("");
  const [txMsg, setTxMsg] = React.useState<string>("");
  const [checking, setChecking] = React.useState(false);
  const [copiedAmt, setCopiedAmt] = React.useState(false);
  const [copiedAddr, setCopiedAddr] = React.useState(false);
  const [copyError, setCopyError] = React.useState(false);
  const amtTimerRef = React.useRef<number | undefined>(undefined);
  const addrTimerRef = React.useRef<number | undefined>(undefined);
  React.useEffect(() => () => {
    window.clearTimeout(amtTimerRef.current);
    window.clearTimeout(addrTimerRef.current);
  }, []);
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
    if (checkout?.status !== "open") return;
    const id = window.setInterval(() => setNowMs(Date.now()), 1000);
    return () => window.clearInterval(id);
  }, [checkout?.status]);

  React.useEffect(() => {
    if (checkout?.status === "paid" && checkout.redirect_url && !embed) {
      const timer = window.setTimeout(() => {
        window.location.href = checkout.redirect_url!;
      }, 3000);
      return () => window.clearTimeout(timer);
    }
  }, [checkout?.status, checkout?.redirect_url, embed]);

  if (!checkout) {
    return (
      <Placeholder
        locale={locale}
        embed={embed}
        loading={query.isLoading}
        missing={query.error?.message === "not_found"}
        busy={query.isFetching}
        retry={() => query.refetch()}
      />
    );
  }

  const refreshFailed = query.isError;
  const available = checkout.chains?.filter((c) => c.tokens?.length) ?? [];
  const activeChain =
    available.find((c) => c.code === selectedChain) ?? available.find((c) => c.recommended) ?? available[0];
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
    Number(checkout.remaining_usd) > 0 &&
    !hasPending &&
    Boolean(checkout.address && activeChain && activeTokenObj);
  const routeKey = [activeChain?.code, activeSym, checkout.address, checkout.remaining_usd].join("/");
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
    const ok = await copyToClipboard(checkout.remaining_usd);
    setCopyError(!ok);
    if (ok) {
      setCopiedAmt(true);
      window.clearTimeout(amtTimerRef.current);
      amtTimerRef.current = window.setTimeout(() => setCopiedAmt(false), 1500);
    }
  }

  async function onCopyAddress() {
    if (!checkout?.address) return;
    const ok = await copyToClipboard(checkout.address);
    setCopyError(!ok);
    if (ok) {
      setCopiedAddr(true);
      window.clearTimeout(addrTimerRef.current);
      addrTimerRef.current = window.setTimeout(() => setCopiedAddr(false), 1500);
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

  const isPaid = checkout.status === "paid";
  const showTransfer = canPay && confirmedRoute === routeKey;
  const amount = isPaid ? checkout.paid_usd : canPay ? checkout.remaining_usd : checkout.amount_usd;
  const network = activeChain?.exchange_network_hint || activeChain?.display_name || "";
  return (
    <Sheet
      locale={locale}
      setLocale={setLocale}
      brand={checkout}
      embed={embed}
      back={showTransfer ? () => setConfirmedRoute("") : undefined}
    >
      {canPay && (
        <div className="pay-total">
          <span>{isPartialPaid ? t.remaining : t.amountDue}</span>
          <div className={cn("pay-amount", amount.length > 10 && "long")}>
            {showTransfer ? (
              <button type="button" onClick={onCopyAmount} aria-label={`${t.copyAmt} ${amount} ${activeSym}`}>
                {amount} <small>{activeSym}</small> {copiedAmt ? <Check size={18} /> : <Copy size={17} />}
              </button>
            ) : (
              <>
                ${amount} <small>USD</small>
              </>
            )}
          </div>
          {expiresMs > 0 && (
            <span className="pay-time">
              <Clock size={13} />
              {t.expiresIn} {formatCountdown(remainingMs)}
            </span>
          )}
        </div>
      )}
      {isPartialPaid && canPay && (
        <div className="pay-notice">
          <b>{t.partialBannerTitle}</b>
          <p>
            {t.paidTotal} ${checkout.paid_usd} / ${checkout.amount_usd}
          </p>
        </div>
      )}
      {isPaid ? (
        <div className="pay-status" role="status">
          <CheckCircle2 className="text-emerald-600" size={46} />
          <h2>{t.paidTitle}</h2>
          <strong className="pay-amount">${amount}</strong>
          <p>{t.paidSub}</p>
          {checkout.redirect_url && (
            <a className="pay-action" href={checkout.redirect_url} target={embed ? "_top" : "_self"} rel="noreferrer">
              {t.returnBtn}
              <ArrowUpRight size={18} />
            </a>
          )}
        </div>
      ) : refreshFailed ? (
        <div className="pay-status" role="alert">
          <WifiOff size={34} />
          <h2>{t.refreshFailedTitle}</h2>
          <p>{t.refreshFailedSub}</p>
          <button type="button" className="pay-action" disabled={query.isFetching} onClick={() => query.refetch()}>
            {t.retry}
          </button>
        </div>
      ) : hasPending ? (
        <div className="pay-status" role="status">
          <Clock size={40} />
          <h2>{t.confirming}</h2>
          <p>
            {t.orderTotal} ${checkout.amount_usd}
          </p>
          <p>{t.wait}</p>
          {checkout.pending_transfers?.map((p) => (
            <div className="pay-progress" key={[p.chain_code, p.tx_hash, p.log_index].join("-")}>
              <div>
                {p.chain_code.toUpperCase()} · {shortHash(p.tx_hash, 8, 6)}
                <b>
                  {p.confirmations} / {p.min_confirmations}
                </b>
              </div>
              <progress aria-label={t.confirming} value={p.confirmations} max={p.min_confirmations} />
            </div>
          ))}
        </div>
      ) : !canPay || !activeChain ? (
        <div className="pay-status" role="alert">
          <CircleAlert size={38} />
          <h2>{isExpired ? t.expiredTitle : checkout.status === "closed" ? t.closedTitle : t.unavailableTitle}</h2>
          <p>{isExpired || checkout.status === "closed" ? t.closedSub : t.unavailableSub}</p>
          {checkout.status === "open" && !isExpired && (
            <button type="button" className="pay-action" disabled={query.isFetching} onClick={() => query.refetch()}>
              {t.retry}
            </button>
          )}
        </div>
      ) : showTransfer ? (
        <div className="pay-transfer">
          <div className="pay-route">
            <ChainIcon chain={activeChain.code} />
            {network} · {activeSym}
            <button type="button" onClick={() => setConfirmedRoute("")}>
              {t.change}
            </button>
          </div>
          {!checkout.simulation && <AddressCode key={routeKey} locale={locale} address={checkout.address} route={network + " · " + activeSym} />}
          <code dir="ltr">{checkout.address}</code>
          <PaymentAction amount={amount + " " + activeSym} network={network} embed={embed} onClick={onCopyAddress}>
            {copiedAddr ? <Check size={17} /> : <Copy size={17} />}
            {copiedAddr ? t.copied : t.copyAddr}
          </PaymentAction>
          {copyError && (
            <p className="pay-notice" role="alert">
              {t.manualCopy}
            </p>
          )}
          {payURI && (
            <a className="pay-wallet" href={payURI}>
              <Wallet size={17} />
              {t.openWallet}
            </a>
          )}
          <div className="pay-caption">
            <strong>
              {t.sendOnly} {activeSym} {t.via} {network}
            </strong>
            <p>
              {activeChain.estimated_arrival ? `${activeChain.estimated_arrival} · ` : ""}
              {t.exchangeFeeTip}
            </p>
          </div>
        </div>
      ) : (
        <>
          <div className="pay-group">
            <CheckoutRow
              label={t.network}
              icon={<ChainIcon chain={activeChain.code} className="size-6" />}
              value={network}
            >
              {available.length > 1 && (
                <select
                  aria-label={t.network}
                  value={activeChain.code}
                  onChange={(e) => {
                    const next = available.find((c) => c.code === e.target.value);
                    setSelectedChain(e.target.value);
                    setSelectedToken(
                      next?.tokens?.find((t) => t.symbol === activeSym)?.symbol ?? next?.tokens?.[0]?.symbol ?? "",
                    );
                  }}
                >
                  {available.map((c) => (
                    <option key={c.code} value={c.code}>
                      {c.exchange_network_hint || c.display_name}
                      {c.recommended && ` · ${t.recommendedShort}`}
                    </option>
                  ))}
                </select>
              )}
            </CheckoutRow>
            <CheckoutRow label={t.asset} icon={<TokenIcon symbol={activeSym} className="size-6" />} value={activeSym}>
              {activeTokens.length > 1 && (
                <select aria-label={t.asset} value={activeSym} onChange={(e) => setSelectedToken(e.target.value)}>
                  {activeTokens.map((tk) => (
                    <option key={tk.symbol}>{tk.symbol}</option>
                  ))}
                </select>
              )}
            </CheckoutRow>
          </div>
          <p className="pay-caption">
            {t.selectHint}
            {activeChain.estimated_arrival ? ` · ${activeChain.estimated_arrival}` : ""}
          </p>
          <PaymentAction amount={amount + " " + activeSym} network={network} embed={embed}
            onClick={() => {
              setCopyError(false);
              setConfirmedRoute(routeKey);
            }}
          >
            {t.continuePay}
          </PaymentAction>
        </>
      )}
      {!canPay && !isPaid && Number(checkout.paid_usd) > 0 && (
        <p className="pay-caption">
          {t.paidTotal} ${checkout.paid_usd} / ${checkout.amount_usd}
        </p>
      )}
      {!isPaid && !refreshFailed && (
        <button
          type="button"
          className="pay-check"
          onClick={() => {
            setSentChain(checkout.pending_transfers?.[0]?.chain_code ?? activeChain?.code ?? "");
            setTxMsg("");
            setTxModalOpen(true);
          }}
        >
          {t.checkTxBtn}
        </button>
      )}
      <div className="pay-reference">
        {t.paymentRef} <span>{checkout.order_id}</span>
      </div>

      <Modal closeLabel={t.close} open={txModalOpen} onOpenChange={setTxModalOpen} title={t.checkTxTitle} size="sm">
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
    </Sheet>
  );
}

function PaymentLinkPage({ locale, setLocale }: LanguageProps) {
  const { slug = "" } = useParams();
  const navigate = useNavigate();
  const [params] = useSearchParams();
  const embed = params.get("embed") === "1";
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
    refetchOnWindowFocus: false,
    retry: false,
  });

  const lnk = query.data;
  if (!lnk) {
    return (
      <Placeholder
        locale={locale}
        embed={embed}
        loading={query.isLoading}
        missing={query.error?.message === "not_found"}
        busy={query.isFetching}
        retry={() => query.refetch()}
      />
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
      navigate(`/pay/${data.public_token}?lang=${locale}${embed ? "&embed=1" : ""}`);
    } catch {
      setErrMsg(t.createOrderFailed);
    } finally {
      setSubmitting(false);
    }
  }

  return (
    <Sheet locale={locale} setLocale={setLocale} brand={lnk} embed={embed}>
      <form className="pay-form" onSubmit={onSubmit}>
        <div>
          <h2>{lnk.title}</h2>
          {lnk.description && <p>{lnk.description}</p>}
        </div>
        {lnk.fixed_amount ? (
          <div className="pay-amount">
            ${lnk.amount_usd} <small>USD</small>
          </div>
        ) : (
          <label>
            {t.customAmount}
            <input
              inputMode="decimal"
              value={amount}
              onChange={(e) => setAmount(e.target.value)}
              placeholder="20.00"
              required
            />
          </label>
        )}
        {lnk.collect_email && (
          <label>
            {t.emailLabel}
            <input
              type="email"
              value={email}
              autoComplete="email"
              onChange={(e) => setEmail(e.target.value)}
              required
            />
          </label>
        )}
        {lnk.collect_note && (
          <label>
            {t.noteLabel}
            <input value={note} onChange={(e) => setNote(e.target.value)} />
          </label>
        )}
        {errMsg && (
          <p className="pay-notice" role="alert">
            {errMsg}
          </p>
        )}
        <button type="submit" className="pay-action" disabled={submitting}>
          {submitting && <LoaderCircle size={18} className="animate-spin" />}
          {t.continuePay}
        </button>
      </form>
    </Sheet>
  );
}

function PaymentRoutes() {
  const [locale, setLocale] = React.useState<Locale>(detectInitialLocale);
  const location = useLocation();
  const t = useDict(locale);
  React.useLayoutEffect(() => {
    document.documentElement.lang = locale;
    document.title = t.checkout;
  }, [locale, t.checkout, location.pathname]);
  return (
    <Routes key={location.pathname}>
      <Route path="/pay/:token" element={<CheckoutPage locale={locale} setLocale={setLocale} />} />
      <Route path="/l/:slug" element={<PaymentLinkPage locale={locale} setLocale={setLocale} />} />
      <Route path="*" element={<Placeholder locale={locale} missing />} />
    </Routes>
  );
}

export function App() {
  return (
    <QueryClientProvider client={queryClient}>
      <BrowserRouter>
        <PaymentRoutes />
      </BrowserRouter>
    </QueryClientProvider>
  );
}
