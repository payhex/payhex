import createClient from "openapi-fetch";
import type { paths } from "./generated.d.ts";

export type PublicPaths = paths;

export function createPublicClient(baseUrl = "") {
  return createClient<paths>({ baseUrl });
}

export interface MoneyParts {
  sign: string;
  whole: string;
  frac: string;
}

/**
 * Splits integer micro-USD (1 USD = 1_000_000 micro) into exact display parts
 * preserving up to 6 decimal places without sub-cent truncation (min 2 decimals).
 */
export function splitMicroUSD(micro: number | undefined | null): MoneyParts {
  const val = Math.trunc(Number(micro ?? 0));
  const sign = val < 0 ? "-" : "";
  const abs = Math.abs(val);
  const wholeNum = Math.floor(abs / 1_000_000);
  const rem = abs % 1_000_000;
  let frac = String(rem).padStart(6, "0").replace(/0+$/, "");
  if (frac.length < 2) {
    frac = frac.padEnd(2, "0");
  }
  return {
    sign,
    whole: wholeNum.toLocaleString("en-US"),
    frac,
  };
}

/**
 * Formats integer micro-USD as exact USD string (e.g. $12,480.50 or $1.2505).
 */
export function formatMicroUSD(micro: number | undefined | null): string {
  const { sign, whole, frac } = splitMicroUSD(micro);
  return `${sign}$${whole}.${frac}`;
}

/**
 * Splits a decimal USD string (e.g. "1250.50") into { sign, whole, frac }.
 */
export function splitUSDString(raw: string | undefined | null): MoneyParts {
  const s = (raw ?? "0.00").trim();
  const sign = s.startsWith("-") ? "-" : "";
  const body = sign ? s.slice(1) : s;
  const [wRaw = "0", fRaw = "00"] = body.split(".");
  const wNum = Number(wRaw.replace(/,/g, ""));
  const whole = Number.isFinite(wNum) ? Math.trunc(wNum).toLocaleString("en-US") : wRaw;
  let frac = fRaw.replace(/0+$/, "");
  if (frac.length < 2) frac = frac.padEnd(2, "0");
  return { sign, whole, frac };
}

export function shortHash(raw: string | undefined | null, head = 6, tail = 4): string {
  if (!raw) return "—";
  if (raw.length <= head + tail + 2) return raw;
  return `${raw.slice(0, head)}…${raw.slice(-tail)}`;
}

export function formatTimestamp(iso: string | undefined | null, locale = "en-US"): string {
  if (!iso) return "—";
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso;
  return new Intl.DateTimeFormat(locale, {
    month: "short",
    day: "2-digit",
    hour: "2-digit",
    minute: "2-digit",
    second: "2-digit",
    hour12: false,
  }).format(d);
}
