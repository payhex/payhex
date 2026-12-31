import React from "react";
import { ChevronsUpDown, Wallet } from "lucide-react";

export type CheckoutBrand = {
  brand_name: string;
  brand_logo_url?: string;
  brand_accent: string;
};

export function logoSource(value?: string) {
  if (!value) return "";
  try {
    const url = new URL(value);
    if (url.protocol === "https:" && !url.username && !url.password) return url.href;
  } catch {
    // The editor also previews partially typed URLs.
  }
  return "";
}

export function CheckoutIdentity({
  brand,
  fallback,
  onLogo,
}: {
  brand: CheckoutBrand;
  fallback: string;
  onLogo?: (src: string) => void;
}) {
  const name = brand.brand_name.trim();
  const logo = logoSource(brand.brand_logo_url);
  const [failed, setFailed] = React.useState("");
  const initial = Array.from(name)[0]?.toUpperCase();
  return (
    <header className="pay-identity">
      <div className="pay-mark" aria-hidden>
        {logo && logo !== failed ? (
          <img
            key={logo}
            src={logo}
            referrerPolicy="no-referrer"
            alt=""
            onLoad={() => onLogo?.(logo)}
            onError={() => {
              setFailed(logo);
              onLogo?.("");
            }}
          />
        ) : (
          initial || <Wallet size={30} strokeWidth={1.8} />
        )}
      </div>
      <h1 dir="auto">{name || fallback}</h1>
    </header>
  );
}

export function CheckoutRow({
  label,
  icon,
  value,
  children,
}: {
  label: string;
  icon: React.ReactNode;
  value: string;
  children?: React.ReactNode;
}) {
  return (
    <div className="pay-row">
      <span>{label}</span>
      <b>
        {icon}
        <span>{value}</span>
      </b>
      {children && (
        <>
          <ChevronsUpDown size={15} aria-hidden />
          {children}
        </>
      )}
    </div>
  );
}
