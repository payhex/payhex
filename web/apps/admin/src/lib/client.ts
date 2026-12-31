import { createAdminClient, type AdminSchemas } from "@payhex/shared/admin";

export const adminApi = createAdminClient("");

export type OverviewView = AdminSchemas["OverviewView"];
export type ChainHealthRow = AdminSchemas["ChainHealthRow"];
export type TransferView = AdminSchemas["TransferView"];
export type PendingTransferView = AdminSchemas["PendingTransferView"];
export type TransferPageView = AdminSchemas["TransferPageView"];
export type AdminOrderView = AdminSchemas["AdminOrderView"];
export type AdminOrderPageView = AdminSchemas["AdminOrderPageView"];
export type ClosedOrderLateReviewView = AdminSchemas["ClosedOrderLateReviewView"];
export type AdminDepositAccountView = AdminSchemas["AdminDepositAccountView"];
export type AdminDepositAccountPageView = AdminSchemas["AdminDepositAccountPageView"];
export type PaymentLinkView = AdminSchemas["PaymentLinkView"];
export type QuarantinedReceiverView = AdminSchemas["QuarantinedReceiverView"];
export type ReceiverAddressView = AdminSchemas["ReceiverAddressView"];
export type SweepSummaryView = AdminSchemas["SweepSummaryView"];
export type SweepSummaryGroup = AdminSchemas["SweepSummaryGroup"];
export type SweepBatchView = AdminSchemas["SweepBatchView"];
export type SweepEvidenceView = AdminSchemas["SweepEvidenceView"];
export type OfflineBatchPlan = AdminSchemas["OfflineBatchPlan"];
export type ApplicationView = AdminSchemas["ApplicationView"];
export type AppChainVaultView = AdminSchemas["AppChainVaultView"];
export type CreatedApp = AdminSchemas["CreatedApp"];
export type TestWebhookResult = AdminSchemas["TestWebhookResult"];
export type WebhookDeliveryView = AdminSchemas["WebhookDeliveryView"];
export type WebhookDeliveryPageView = AdminSchemas["WebhookDeliveryPageView"];
export type SettingsView = AdminSchemas["SettingsView"];
export type AuditLogView = AdminSchemas["AuditLogView"];
export type AuditLogPageView = AdminSchemas["AuditLogPageView"];
export type SearchResultView = AdminSchemas["SearchResultView"];
export type SystemContractsView = AdminSchemas["SystemContractsView"];
export type ChainContractStatus = AdminSchemas["ChainContractStatus"];

export interface ProblemDetailItem {
  location?: string;
  message?: string;
  value?: unknown;
}

export class ApiError extends Error {
  status?: number;
  details: ProblemDetailItem[];

  constructor(message: string, status?: number, details: ProblemDetailItem[] = []) {
    super(message);
    this.name = "ApiError";
    this.status = status;
    this.details = details;
  }

  detailValue(location: string): string {
    const item = this.details.find((d) => d.location === location);
    return item?.value !== undefined && item?.value !== null ? String(item.value) : "";
  }
}

export function extractErrorMessage(err: unknown, fallback = "Request failed"): string {
  if (!err) return fallback;
  if (typeof err === "string") return err;
  if (err instanceof Error) return err.message || fallback;
  if (typeof err === "object") {
    const e = err as { detail?: string; title?: string; message?: string; errors?: Array<{ message?: string }> };
    if (e.detail) return e.detail;
    if (e.errors?.[0]?.message) return e.errors[0].message;
    if (e.title) return e.title;
    if (e.message) return e.message;
  }
  return fallback;
}

export function unwrap<T>(res: { data?: T; error?: unknown }): T {
  if (res.error !== undefined || res.data === undefined) {
    const raw = (res.error && typeof res.error === "object" ? res.error : {}) as {
      status?: number;
      errors?: ProblemDetailItem[];
    };
    throw new ApiError(extractErrorMessage(res.error), raw.status, Array.isArray(raw.errors) ? raw.errors : []);
  }
  return res.data;
}

const EXPLORER_MAP: Record<string, string> = {
  bsc: "https://bscscan.com",
  arbitrum: "https://arbiscan.io",
  base: "https://basescan.org",
  polygon: "https://polygonscan.com",
};

export function explorerTxUrl(chain: string, txHash?: string | null, baseOverride?: string): string | undefined {
  if (!txHash) return undefined;
  const base = (baseOverride || EXPLORER_MAP[chain.toLowerCase()] || "").replace(/\/+$/, "");
  return base ? `${base}/tx/${txHash}` : undefined;
}

export function explorerAddrUrl(chain: string, addr?: string | null, baseOverride?: string): string | undefined {
  if (!addr) return undefined;
  const base = (baseOverride || EXPLORER_MAP[chain.toLowerCase()] || "").replace(/\/+$/, "");
  return base ? `${base}/address/${addr}` : undefined;
}

export function usdToMicro(raw: string): number {
  const cleaned = raw.trim();
  if (!/^\d+(\.\d{0,6})?$/.test(cleaned)) return -1;
  const [w, f = ""] = cleaned.split(".");
  return Number(w) * 1_000_000 + Number(f.padEnd(6, "0"));
}

export function prettyJSON(raw: string | undefined | null): string {
  if (!raw) return "{}";
  try {
    return JSON.stringify(JSON.parse(raw), null, 2);
  } catch {
    return raw;
  }
}

export function downloadTextFile(filename: string, content: string, mime = "application/json;charset=utf-8"): void {
  const blob = new Blob([content], { type: mime });
  const url = URL.createObjectURL(blob);
  const a = document.createElement("a");
  a.href = url;
  a.download = filename;
  document.body.appendChild(a);
  a.click();
  document.body.removeChild(a);
  URL.revokeObjectURL(url);
}
