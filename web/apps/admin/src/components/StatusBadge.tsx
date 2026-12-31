import { Badge, type BadgeTone } from "@payhex/ui";
import { useAdminI18n } from "../lib/i18n";

const TONE_MAP: Record<string, BadgeTone> = {
  credited: "ok",
  paid: "ok",
  clean: "ok",
  active: "ok",
  delivered: "ok",
  confirmed: "ok",

  open: "info",
  pending: "info",

  manual_review: "warn",
  error: "warn",
  needs_attention: "warn",
  paused: "warn",

  rejected: "danger",
  flagged: "danger",
  exhausted: "danger",
  voided: "warn",
  treasury_only: "info",

  closed: "neutral",
  below_minimum: "neutral",
  disabled: "neutral",
};

export function StatusBadge({ status, className }: { status: string; className?: string }) {
  const { formatStatus } = useAdminI18n();
  const tone = TONE_MAP[status.toLowerCase()] ?? "neutral";
  return (
    <Badge tone={tone} dot className={className}>
      {formatStatus(status)}
    </Badge>
  );
}
