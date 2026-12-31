import React from "react";
import { Check, Monitor, Smartphone } from "lucide-react";
import { ChainIcon, CheckoutIdentity, CheckoutRow, TokenIcon, logoSource, type CheckoutBrand } from "@payhex/ui";
import { useAdminI18n } from "../lib/i18n";

export const emptyBrand: CheckoutBrand = { brand_name: "", brand_logo_url: "", brand_accent: "graphite" };

export function brandFields(brand: CheckoutBrand, invalidMessage: string) {
  const logo = brand.brand_logo_url?.trim() ?? "";
  if (logo && !logoSource(logo)) throw new Error(invalidMessage);
  return { ...brand, brand_name: brand.brand_name.trim(), brand_logo_url: logo };
}

export function BrandEditor({ brand, onChange }: { brand: CheckoutBrand; onChange: (brand: CheckoutBrand) => void }) {
  const { t } = useAdminI18n();
  const [mobile, setMobile] = React.useState(true);
  const colors = [
    ["graphite", t.brandGraphite, "#191a1e"],
    ["blue", t.brandBlue, "#06c"],
    ["indigo", t.brandIndigo, "#5450ca"],
  ];
  return (
    <section className="brand-settings">
      <h3>{t.brandSection}</h3>
      <div className="grid gap-3 sm:grid-cols-2">
        <label>
          {t.brandName}
          <input
            value={brand.brand_name}
            placeholder="Acme Pay"
            onChange={(e) => onChange({ ...brand, brand_name: e.target.value })}
          />
        </label>
        <label>
          {t.brandLogo}
          <input
            type="url"
            value={brand.brand_logo_url ?? ""}
            placeholder="https://…"
            onChange={(e) => onChange({ ...brand, brand_logo_url: e.target.value })}
          />
        </label>
      </div>
      <p className="text-[var(--ph-ink-muted)]">{t.brandHelp}</p>
      <div className="flex flex-wrap items-center justify-between gap-2">
        <span>{t.brandColor}</span>
        <div className="flex gap-1">
          {colors.map(([key, label, color]) => (
            <button
              type="button"
              className="brand-swatch"
              aria-label={label}
              title={label}
              key={key}
              aria-pressed={key === brand.brand_accent}
              style={{ backgroundColor: color }}
              onClick={() => onChange({ ...brand, brand_accent: key })}
            >
              {key === brand.brand_accent && <Check size={15} strokeWidth={3} />}
            </button>
          ))}
        </div>
      </div>
      <div className="brand-preview" data-mobile={mobile}>
        <div className="mb-3 flex items-center justify-between">
          <span>{t.brandPreview}</span>
          <div className="brand-viewport">
            <button type="button" aria-pressed={mobile} onClick={() => setMobile(true)}>
              <Smartphone size={13} />
              {t.brandMobile}
            </button>
            <button type="button" aria-pressed={!mobile} onClick={() => setMobile(false)}>
              <Monitor size={13} />
              {t.brandDesktop}
            </button>
          </div>
        </div>
        <div className="pay-sheet" data-accent={brand.brand_accent}>
          <CheckoutIdentity brand={brand} fallback={t.brandNeutral} />
          <div className="pay-amount">
            $25.00 <small>USD</small>
          </div>
          <div className="pay-group">
            <CheckoutRow label={t.brandNetwork} value="BSC (BEP20)" icon={<ChainIcon chain="bsc" />} />
            <CheckoutRow label={t.brandAsset} value="USDT" icon={<TokenIcon symbol="USDT" />} />
          </div>
          <span className="pay-action">{t.brandAction}</span>
        </div>
      </div>
    </section>
  );
}
