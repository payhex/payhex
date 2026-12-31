import { AlertTriangle } from "lucide-react";
import { Button } from "@payhex/ui";
import { useAdminI18n } from "../lib/i18n";

export function QueryFailure({ query }: { query: { isFetching: boolean; refetch(): Promise<unknown> } }) {
  const { t } = useAdminI18n();
  return (
    <div role="alert" className="flex flex-wrap items-center gap-3 rounded-xl border border-[var(--ph-border)] bg-white p-4 text-sm">
      <AlertTriangle className="h-4 w-4 text-amber-600" />
      <span className="flex-1">{t.loadFailed}</span>
      <Button size="sm" variant="secondary" disabled={query.isFetching} onClick={() => query.refetch()}>
        {t.refresh}
      </Button>
    </div>
  );
}
