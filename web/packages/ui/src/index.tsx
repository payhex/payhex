import { splitMicroUSD, splitUSDString } from "@payhex/shared";
import React from "react";
import { Dialog } from "@base-ui/react/dialog";
import { Switch as BaseSwitch } from "@base-ui/react/switch";
import { QRCodeSVG } from "qrcode.react";
import { clsx } from "clsx";
import { twMerge } from "tailwind-merge";
import { Check, CheckCircle2, Copy, ExternalLink, Info, AlertCircle, X } from "lucide-react";

export function cn(...inputs: Array<string | undefined | null | false>) {
  return twMerge(clsx(inputs));
}

export async function copyToClipboard(value: string): Promise<boolean> {
  try {
    if (navigator.clipboard?.writeText) {
      await navigator.clipboard.writeText(value);
      return true;
    }
  } catch {
    // Fallback below
  }
  try {
    const ta = document.createElement("textarea");
    ta.value = value;
    ta.setAttribute("readonly", "");
    ta.style.position = "fixed";
    ta.style.top = "-9999px";
    ta.style.opacity = "0";
    document.body.appendChild(ta);
    ta.select();
    ta.setSelectionRange(0, value.length);
    const ok = document.execCommand("copy");
    document.body.removeChild(ta);
    return ok;
  } catch {
    return false;
  }
}

export function PayHexMark({ className }: { className?: string }) {
  return (
    <svg viewBox="0 0 28 28" fill="none" className={cn("h-6 w-6 shrink-0", className)} aria-hidden="true">
      <path d="M14 2L24.4 8V20L14 26L3.6 20V8L14 2Z" fill="#155EEF" />
      <path d="M14 7.5L19.6 10.75V17.25L14 20.5L8.4 17.25V10.75L14 7.5Z" stroke="#FFFFFF" strokeWidth="1.9" />
      <circle cx="14" cy="14" r="2.1" fill="#FFFFFF" />
    </svg>
  );
}

export function ChainIcon({ chain, className }: { chain: string; className?: string }) {
  const code = chain.toLowerCase();
  const baseCls = cn("h-5 w-5 shrink-0", className);
  if (code === "bsc") {
    return (
      <svg viewBox="0 0 24 24" fill="none" className={baseCls} aria-hidden="true">
        <rect width="24" height="24" rx="6" fill="#FEF6E0" />
        <path
          d="M12 5.5L14.3 7.8L12 10.1L9.7 7.8L12 5.5ZM16.2 9.7L18.5 12L16.2 14.3L13.9 12L16.2 9.7ZM7.8 9.7L10.1 12L7.8 14.3L5.5 12L7.8 9.7ZM12 13.9L14.3 16.2L12 18.5L9.7 16.2L12 13.9ZM12 10.8L13.2 12L12 13.2L10.8 12L12 10.8Z"
          fill="#D99B00"
        />
      </svg>
    );
  }
  if (code === "arbitrum") {
    return (
      <svg viewBox="0 0 24 24" fill="none" className={baseCls} aria-hidden="true">
        <rect width="24" height="24" rx="6" fill="#EBF3FE" />
        <path d="M12 5L18 8.4V15.6L12 19L6 15.6V8.4L12 5Z" fill="#213147" />
        <path d="M12.7 9.4L15.4 15.8H13.6L11.7 11.4L12.7 9.4ZM10.4 11.5L12.1 15.8H10.3L8.8 12.6L10.4 11.5Z" fill="#12AAFF" />
      </svg>
    );
  }
  if (code === "base") {
    return (
      <svg viewBox="0 0 24 24" fill="none" className={baseCls} aria-hidden="true">
        <rect width="24" height="24" rx="6" fill="#EFF4FF" />
        <circle cx="12" cy="12" r="6.5" fill="#0052FF" />
        <rect x="5.5" y="11.1" width="7.2" height="1.8" fill="#EFF4FF" />
      </svg>
    );
  }
  if (code === "polygon") {
    return (
      <svg viewBox="0 0 24 24" fill="none" className={baseCls} aria-hidden="true">
        <rect width="24" height="24" rx="6" fill="#F3EEFE" />
        <path
          d="M15.4 9.5L13.1 8.2C12.4 7.8 11.6 7.8 10.9 8.2L8.6 9.5C7.9 9.9 7.5 10.6 7.5 11.4V14C7.5 14.8 7.9 15.5 8.6 15.9L10.9 17.2C11.6 17.6 12.4 17.6 13.1 17.2L15.4 15.9C16.1 15.5 16.5 14.8 16.5 14V11.4C16.5 10.6 16.1 9.9 15.4 9.5Z"
          stroke="#7B3FE4"
          strokeWidth="1.9"
          strokeLinejoin="round"
        />
      </svg>
    );
  }
  return (
    <svg viewBox="0 0 24 24" fill="none" className={baseCls} aria-hidden="true">
      <rect width="24" height="24" rx="6" fill="#F2F4F7" />
      <circle cx="12" cy="12" r="5" stroke="#6B7280" strokeWidth="1.75" />
    </svg>
  );
}

export function TokenIcon({ symbol, className }: { symbol: string; className?: string }) {
  const sym = symbol.toUpperCase();
  const baseCls = cn("h-4 w-4 shrink-0", className);
  if (sym === "USDT") {
    return (
      <svg viewBox="0 0 20 20" fill="none" className={baseCls} aria-hidden="true">
        <circle cx="10" cy="10" r="9" fill="#26A17B" />
        <path d="M6.2 6.5H13.8V8.1H10.9V14.2H9.1V8.1H6.2V6.5Z" fill="#FFFFFF" />
        <ellipse cx="10" cy="10.2" rx="4.2" ry="1.15" stroke="#FFFFFF" strokeWidth="1.1" />
      </svg>
    );
  }
  if (sym === "USDC") {
    return (
      <svg viewBox="0 0 20 20" fill="none" className={baseCls} aria-hidden="true">
        <circle cx="10" cy="10" r="9" fill="#2775CA" />
        <text x="10" y="13.6" textAnchor="middle" fill="#FFFFFF" fontSize="10.5" fontWeight="700" fontFamily="Inter, sans-serif">
          $
        </text>
      </svg>
    );
  }
  return (
    <svg viewBox="0 0 20 20" fill="none" className={baseCls} aria-hidden="true">
      <circle cx="10" cy="10" r="9" fill="#6B7280" />
    </svg>
  );
}

export function Card({
  className,
  children,
}: {
  className?: string;
  children: React.ReactNode;
}) {
  return (
    <div
      className={cn(
        "rounded-xl border border-[var(--ph-border)] bg-[var(--ph-surface)] shadow-[0_1px_2px_rgba(16,24,40,0.03)]",
        className,
      )}
    >
      {children}
    </div>
  );
}

export function Button({
  variant = "primary",
  size = "md",
  className,
  ...props
}: React.ButtonHTMLAttributes<HTMLButtonElement> & {
  variant?: "primary" | "accent" | "secondary" | "ghost" | "danger" | "danger-solid";
  size?: "xs" | "sm" | "md";
}) {
  const styles = {
    primary:
      "bg-[var(--ph-action)] text-white hover:bg-[var(--ph-action-hover)] shadow-[0_1px_2px_rgba(16,24,40,0.08)] disabled:opacity-45",
    accent:
      "bg-[var(--ph-primary)] text-white hover:bg-[var(--ph-primary-hover)] shadow-[0_1px_2px_rgba(21,94,239,0.2)] disabled:opacity-45",
    secondary:
      "bg-[var(--ph-surface)] text-[var(--ph-ink)] border border-[var(--ph-border)] hover:bg-[var(--ph-surface-hover)] hover:border-[var(--ph-border-strong)] shadow-[0_1px_1px_rgba(16,24,40,0.02)] disabled:opacity-45",
    ghost:
      "bg-transparent text-[var(--ph-ink-secondary)] hover:bg-[var(--ph-surface-hover)] hover:text-[var(--ph-ink)] disabled:opacity-45",
    danger:
      "bg-[var(--ph-danger-bg)] text-[var(--ph-danger-ink)] border border-[#fecdca] hover:bg-[#fee4e2] disabled:opacity-45",
    "danger-solid":
      "bg-[#d92d20] text-white hover:bg-[#b42318] shadow-[0_1px_2px_rgba(217,45,32,0.2)] disabled:opacity-45",
  };
  const sizes = {
    xs: "h-7 px-2.5 text-xs rounded-lg",
    sm: "h-8 px-3 text-xs rounded-lg",
    md: "h-9 px-3.5 text-[13px] rounded-lg",
  };
  return (
    <button
      {...props}
      className={cn(
        "inline-flex shrink-0 items-center justify-center gap-1.5 font-medium whitespace-nowrap transition-colors cursor-pointer disabled:cursor-not-allowed",
        styles[variant],
        sizes[size],
        className,
      )}
    />
  );
}

export type BadgeTone = "neutral" | "ok" | "warn" | "danger" | "info";

export function Badge({
  tone = "neutral",
  dot = false,
  title,
  children,
  className,
}: {
  tone?: BadgeTone;
  dot?: boolean;
  title?: string;
  children: React.ReactNode;
  className?: string;
}) {
  const tones: Record<BadgeTone, string> = {
    neutral: "bg-[#f2f4f7] text-[#344054]",
    ok: "bg-[var(--ph-ok-bg)] text-[var(--ph-ok-ink)]",
    warn: "bg-[var(--ph-warn-bg)] text-[var(--ph-warn-ink)]",
    danger: "bg-[var(--ph-danger-bg)] text-[var(--ph-danger-ink)]",
    info: "bg-[var(--ph-info-bg)] text-[var(--ph-info-ink)]",
  };
  const dots: Record<BadgeTone, string> = {
    neutral: "bg-[#667085]",
    ok: "bg-[var(--ph-ok-dot)]",
    warn: "bg-[var(--ph-warn-dot)]",
    danger: "bg-[var(--ph-danger-dot)]",
    info: "bg-[var(--ph-info-dot)]",
  };
  return (
    <span
      title={title}
      className={cn(
        "inline-flex shrink-0 items-center gap-1.5 rounded-full px-2 py-0.5 text-[11px] font-medium leading-4 whitespace-nowrap",
        tones[tone],
        className,
      )}
    >
      {dot && <span className={cn("h-1.5 w-1.5 shrink-0 rounded-full", dots[tone])} aria-hidden="true" />}
      {children}
    </span>
  );
}

export function MoneyAmount({
  micro,
  amountStr,
  prefix = "$",
  suffix,
  className,
  mutedFrac = true,
}: {
  micro?: number | null;
  amountStr?: string | null;
  prefix?: string;
  suffix?: string;
  className?: string;
  mutedFrac?: boolean;
}) {
  const { sign, whole, frac } = typeof micro === "number" ? splitMicroUSD(micro) : splitUSDString(amountStr);
  return (
    <span className={cn("font-mono-num inline-flex items-baseline whitespace-nowrap", className)}>
      <span>
        {sign}
        {prefix}
        {whole}
      </span>
      <span className={cn(mutedFrac ? "text-[var(--ph-ink-muted)] font-normal" : "")}>.{frac}</span>
      {suffix && <span className="ml-1 font-sans text-[0.75em] font-medium text-[var(--ph-ink-muted)]">{suffix}</span>}
    </span>
  );
}

export function AddressPill({
  value,
  head = 6,
  tail = 4,
  explorerUrl,
  className,
}: {
  value?: string | null;
  head?: number;
  tail?: number;
  explorerUrl?: string;
  className?: string;
}) {
  const [copied, setCopied] = React.useState(false);
  if (!value) return <span className="text-[var(--ph-ink-faint)]">—</span>;
  const shortened = value.length <= head + tail + 2 ? value : `${value.slice(0, head)}…${value.slice(-tail)}`;

  async function onCopy(e: React.MouseEvent) {
    e.stopPropagation();
    if (await copyToClipboard(value!)) {
      setCopied(true);
      window.setTimeout(() => setCopied(false), 1400);
    }
  }

  return (
    <span className={cn("inline-flex items-center gap-1", className)}>
      <button
        type="button"
        onClick={onCopy}
        title={copied ? "Copied" : value}
        className="inline-flex items-center gap-1 rounded-md border border-[var(--ph-border)] bg-[var(--ph-surface-muted)] px-1.5 py-0.5 font-mono-num text-[11px] text-[var(--ph-ink)] hover:border-[var(--ph-border-strong)] hover:bg-[var(--ph-surface-hover)] cursor-pointer transition-colors"
      >
        <span>{shortened}</span>
        {copied ? (
          <Check className="h-3 w-3 text-[var(--ph-ok-ink)]" />
        ) : (
          <Copy className="h-2.5 w-2.5 text-[var(--ph-ink-faint)]" />
        )}
      </button>
      {explorerUrl && (
        <a
          href={explorerUrl}
          target="_blank"
          rel="noopener noreferrer"
          onClick={(e) => e.stopPropagation()}
          title="View on block explorer"
          className="inline-flex h-5 w-5 items-center justify-center rounded text-[var(--ph-ink-faint)] hover:bg-[var(--ph-surface-hover)] hover:text-[var(--ph-primary)] transition-colors"
        >
          <ExternalLink className="h-3 w-3" />
        </a>
      )}
    </span>
  );
}

export function CopyButton({
  value,
  label = "Copy",
  copiedLabel = "Copied",
  iconOnly = false,
  className,
}: {
  value: string;
  label?: string;
  copiedLabel?: string;
  iconOnly?: boolean;
  className?: string;
}) {
  const [copied, setCopied] = React.useState(false);
  async function onCopy(e: React.MouseEvent) {
    e.stopPropagation();
    if (await copyToClipboard(value)) {
      setCopied(true);
      window.setTimeout(() => setCopied(false), 1500);
    }
  }
  if (iconOnly) {
    return (
      <button
        type="button"
        title={copied ? copiedLabel : label}
        onClick={onCopy}
        className={cn(
          "inline-flex h-7 w-7 shrink-0 items-center justify-center rounded-md text-[var(--ph-ink-muted)] hover:bg-[var(--ph-surface-hover)] hover:text-[var(--ph-ink)] cursor-pointer transition-colors",
          className,
        )}
      >
        {copied ? <Check className="h-3.5 w-3.5 text-[var(--ph-ok-ink)]" /> : <Copy className="h-3.5 w-3.5" />}
      </button>
    );
  }
  return (
    <Button type="button" variant="secondary" size="sm" onClick={onCopy} className={className}>
      {copied ? <Check className="h-3.5 w-3.5 text-[var(--ph-ok-ink)]" /> : <Copy className="h-3.5 w-3.5" />}
      <span>{copied ? copiedLabel : label}</span>
    </Button>
  );
}

export function QrCode({ value, size = 164 }: { value: string; size?: number }) {
  return (
    <div className="inline-flex rounded-xl border border-[var(--ph-border)] bg-white p-3 shadow-[0_1px_2px_rgba(16,24,40,0.04)]">
      <QRCodeSVG value={value} size={size} level="M" includeMargin={false} />
    </div>
  );
}

export function Switch({
  checked,
  onCheckedChange,
  disabled,
  ariaLabel,
}: {
  checked: boolean;
  onCheckedChange: (checked: boolean) => void;
  disabled?: boolean;
  ariaLabel?: string;
}) {
  return (
    <BaseSwitch.Root
      checked={checked}
      onCheckedChange={onCheckedChange}
      disabled={disabled}
      aria-label={ariaLabel}
      className={cn(
        "relative inline-flex h-5 w-9 shrink-0 items-center rounded-full border border-transparent transition-colors cursor-pointer disabled:cursor-not-allowed disabled:opacity-45",
        checked ? "bg-[var(--ph-action)]" : "bg-[#d0d5dd]",
      )}
    >
      <BaseSwitch.Thumb
        className={cn(
          "pointer-events-none block h-4 w-4 rounded-full bg-white shadow-xs transition-transform",
          checked ? "translate-x-4" : "translate-x-0.5",
        )}
      />
    </BaseSwitch.Root>
  );
}

export function Tabs<T extends string>({
  value,
  onChange,
  items,
  className,
}: {
  value: T;
  onChange: (value: T) => void;
  items: Array<{ value: T; label: string; count?: number }>;
  className?: string;
}) {
  return (
    <div className={cn("flex items-center gap-1 border-b border-[var(--ph-border)]", className)}>
      {items.map((item) => {
        const active = item.value === value;
        return (
          <button
            key={item.value}
            type="button"
            onClick={() => onChange(item.value)}
            className={cn(
              "relative -mb-px inline-flex items-center gap-1.5 px-3 py-2.5 text-[13px] font-medium transition-colors cursor-pointer",
              active
                ? "border-b-2 border-[var(--ph-ink)] text-[var(--ph-ink)]"
                : "border-b-2 border-transparent text-[var(--ph-ink-muted)] hover:text-[var(--ph-ink)]",
            )}
          >
            <span>{item.label}</span>
            {typeof item.count === "number" && item.count > 0 && (
              <span
                className={cn(
                  "rounded-full px-1.5 py-0.2 text-[11px] font-mono-num",
                  active ? "bg-[#f2f4f7] text-[var(--ph-ink)]" : "bg-[#f2f4f7] text-[var(--ph-ink-muted)]",
                )}
              >
                {item.count}
              </span>
            )}
          </button>
        );
      })}
    </div>
  );
}

export function EmptyState({
  icon,
  title,
  description,
  action,
  className,
}: {
  icon?: React.ReactNode;
  title: string;
  description?: string;
  action?: React.ReactNode;
  className?: string;
}) {
  return (
    <div className={cn("flex flex-col items-center justify-center px-6 py-12 text-center", className)}>
      {icon && (
        <div className="mb-3 flex h-10 w-10 items-center justify-center rounded-xl border border-[var(--ph-border)] bg-[var(--ph-surface-muted)] text-[var(--ph-ink-muted)]">
          {icon}
        </div>
      )}
      <p className="text-[13px] font-semibold text-[var(--ph-ink)]">{title}</p>
      {description && <p className="mt-1 max-w-sm text-xs leading-relaxed text-[var(--ph-ink-muted)]">{description}</p>}
      {action && <div className="mt-4">{action}</div>}
    </div>
  );
}

export function Modal({
  open,
  onOpenChange,
  closeLabel = "Close",
  title,
  description,
  size = "md",
  children,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  closeLabel?: string;
  title: string;
  description?: string;
  size?: "sm" | "md" | "lg";
  children: React.ReactNode;
}) {
  const widths = {
    sm: "w-[min(92vw,420px)]",
    md: "w-[min(92vw,520px)]",
    lg: "w-[min(94vw,660px)]",
  };
  return (
    <Dialog.Root open={open} onOpenChange={onOpenChange}>
      <Dialog.Portal>
        <Dialog.Backdrop className="fixed inset-0 z-40 bg-[#111318]/30 backdrop-blur-[2px]" />
        <Dialog.Popup
          className={cn(
            "fixed left-1/2 top-1/2 z-50 flex max-h-[86vh] -translate-x-1/2 -translate-y-1/2 flex-col rounded-2xl border border-[var(--ph-border)] bg-[var(--ph-surface)] shadow-[0_20px_48px_rgba(16,24,40,0.14)] outline-none",
            widths[size],
          )}
        >
          <div className="flex items-start justify-between gap-4 border-b border-[var(--ph-border)] px-5 py-4">
            <div>
              <Dialog.Title className="text-[15px] font-semibold text-[var(--ph-ink)]">{title}</Dialog.Title>
              {description && <p className="mt-0.5 text-xs text-[var(--ph-ink-muted)]">{description}</p>}
            </div>
            <Dialog.Close aria-label={closeLabel} className="inline-flex h-10 w-10 sm:h-8 sm:w-8 shrink-0 items-center justify-center rounded-lg text-[var(--ph-ink-muted)] hover:bg-[var(--ph-surface-hover)] hover:text-[var(--ph-ink)] cursor-pointer">
              <X className="h-4 w-4" />
            </Dialog.Close>
          </div>
          <div className="overflow-y-auto px-5 py-4">{children}</div>
        </Dialog.Popup>
      </Dialog.Portal>
    </Dialog.Root>
  );
}

export function Drawer({
  open,
  onOpenChange,
  closeLabel = "Close",
  title,
  subtitle,
  width = "w-[min(94vw,460px)]",
  footer,
  children,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  closeLabel?: string;
  title: string;
  subtitle?: React.ReactNode;
  width?: string;
  footer?: React.ReactNode;
  children: React.ReactNode;
}) {
  return (
    <Dialog.Root open={open} onOpenChange={onOpenChange}>
      <Dialog.Portal>
        <Dialog.Backdrop className="fixed inset-0 z-40 bg-[#111318]/20 backdrop-blur-[1px]" />
        <Dialog.Popup
          className={cn(
            "fixed inset-y-0 right-0 z-50 flex flex-col border-l border-[var(--ph-border)] bg-[var(--ph-surface)] shadow-[-8px_0_32px_rgba(16,24,40,0.08)] outline-none",
            width,
          )}
        >
          <div className="flex items-start justify-between gap-3 border-b border-[var(--ph-border)] px-5 py-4">
            <div className="min-w-0">
              <Dialog.Title className="truncate text-[15px] font-semibold text-[var(--ph-ink)]">{title}</Dialog.Title>
              {subtitle && <div className="mt-1 text-xs text-[var(--ph-ink-muted)]">{subtitle}</div>}
            </div>
            <Dialog.Close aria-label={closeLabel} className="inline-flex h-10 w-10 sm:h-8 sm:w-8 shrink-0 items-center justify-center rounded-lg text-[var(--ph-ink-muted)] hover:bg-[var(--ph-surface-hover)] hover:text-[var(--ph-ink)] cursor-pointer">
              <X className="h-4 w-4" />
            </Dialog.Close>
          </div>
          <div className="flex-1 overflow-y-auto px-5 py-4">{children}</div>
          {footer && <div className="border-t border-[var(--ph-border)] bg-[var(--ph-surface-muted)] px-5 py-3.5">{footer}</div>}
        </Dialog.Popup>
      </Dialog.Portal>
    </Dialog.Root>
  );
}

export function CommandDialog({
  open,
  onOpenChange,
  children,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  children: React.ReactNode;
}) {
  return (
    <Dialog.Root open={open} onOpenChange={onOpenChange}>
      <Dialog.Portal>
        <Dialog.Backdrop className="fixed inset-0 z-50 bg-[#111318]/30 backdrop-blur-[2px]" />
        <Dialog.Popup className="fixed left-1/2 top-[14vh] z-50 flex max-h-[72vh] w-[min(94vw,560px)] -translate-x-1/2 flex-col overflow-hidden rounded-2xl border border-[var(--ph-border)] bg-[var(--ph-surface)] shadow-[0_24px_60px_rgba(16,24,40,0.18)] outline-none">
          {children}
        </Dialog.Popup>
      </Dialog.Portal>
    </Dialog.Root>
  );
}

interface ToastItem {
  id: number;
  tone: "ok" | "danger" | "info";
  message: string;
}

interface ToastContextValue {
  push: (message: string, tone?: "ok" | "danger" | "info") => void;
}

const ToastContext = React.createContext<ToastContextValue>({
  push: () => {},
});

export function ToastProvider({ children }: { children: React.ReactNode }) {
  const [items, setItems] = React.useState<ToastItem[]>([]);
  const seqRef = React.useRef(1);

  const push = React.useCallback((message: string, tone: "ok" | "danger" | "info" = "ok") => {
    const id = seqRef.current++;
    setItems((prev) => [...prev.slice(-3), { id, tone, message }]);
    window.setTimeout(() => {
      setItems((prev) => prev.filter((item) => item.id !== id));
    }, 3600);
  }, []);

  return (
    <ToastContext.Provider value={{ push }}>
      {children}
      <div className="pointer-events-none fixed bottom-4 right-4 z-50 flex flex-col gap-2">
        {items.map((item) => (
          <div
            key={item.id}
            className={cn(
              "pointer-events-auto flex max-w-sm items-center gap-2.5 rounded-xl border px-3.5 py-2.5 text-xs font-medium shadow-[0_8px_24px_rgba(16,24,40,0.12)]",
              item.tone === "ok" && "border-[#abefc6] bg-[var(--ph-surface)] text-[var(--ph-ink)]",
              item.tone === "danger" && "border-[#fecdca] bg-[var(--ph-danger-bg)] text-[var(--ph-danger-ink)]",
              item.tone === "info" && "border-[var(--ph-border)] bg-[var(--ph-surface)] text-[var(--ph-ink)]",
            )}
          >
            {item.tone === "ok" && <CheckCircle2 className="h-4 w-4 shrink-0 text-[var(--ph-ok-dot)]" />}
            {item.tone === "danger" && <AlertCircle className="h-4 w-4 shrink-0 text-[var(--ph-danger-dot)]" />}
            {item.tone === "info" && <Info className="h-4 w-4 shrink-0 text-[var(--ph-info-dot)]" />}
            <span className="leading-snug">{item.message}</span>
            <button
              type="button"
              onClick={() => setItems((prev) => prev.filter((x) => x.id !== item.id))}
              className="ml-auto text-[var(--ph-ink-faint)] hover:text-[var(--ph-ink)] cursor-pointer"
            >
              <X className="h-3.5 w-3.5" />
            </button>
          </div>
        ))}
      </div>
    </ToastContext.Provider>
  );
}

export function useToast() {
  return React.useContext(ToastContext);
}

export * from "./CheckoutBrand";
