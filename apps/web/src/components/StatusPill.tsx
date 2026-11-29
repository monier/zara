import type { JobRunStatus } from "../services/api/admin";
import { strings } from "../strings";

const pillClass: Record<string, string> = {
  succeeded: "text-emerald-800 bg-emerald-50 dark:text-emerald-300 dark:bg-emerald-950",
  failed: "text-red-800 bg-red-50 dark:text-red-300 dark:bg-red-950",
  cancelled: "text-red-800 bg-red-50 dark:text-red-300 dark:bg-red-950",
  skipped: "text-stone-700 bg-stone-100 dark:text-stone-300 dark:bg-stone-800",
};

/** A run's status as a coloured pill (mockup "Jobs"). */
export function StatusPill({ status }: { status: JobRunStatus }) {
  return (
    <span
      data-testid="run-status"
      className={`rounded-full px-2 py-0.5 text-xs font-semibold ${pillClass[status] ?? "bg-amber-100 text-amber-950 dark:bg-amber-900 dark:text-amber-100"}`}
    >
      {strings.jobs.statuses[status] ?? status}
    </span>
  );
}
