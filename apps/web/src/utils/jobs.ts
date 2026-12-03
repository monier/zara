// Formatting of retention runs for the Jobs pages (counts, durations).
import type { JobRun, RemovedCounts } from "../services/api/admin";
import { strings } from "../strings";

/** The counts every run of a job names, even at zero (the mockup's "Removed" column). */
const PRIMARY: Record<string, (keyof RemovedCounts)[]> = {
  "vault-retention": ["vaults", "uploads"],
  "account-retention": ["accounts", "registrations"],
  "vault-expiry": ["vaults"],
};

const ORDER: (keyof RemovedCounts)[] = [
  "vaults",
  "uploads",
  "accounts",
  "registrations",
  "orphanVaultChunks",
  "orphanItemChunks",
  "stagingChunks",
  "sessions",
  "viewerSessions",
  "viewerAttempts",
  "viewerStreams",
  "viewers",
  "rateEvents",
  "oidcStates",
];

/** Each removed kind as words: the job's primary counts, then every other non-zero one. */
export function removedParts(run: Pick<JobRun, "job" | "removed">, all = false): string[] {
  const primary = PRIMARY[run.job] ?? [];
  return ORDER.filter((key) => primary.includes(key) || (run.removed[key] ?? 0) > 0)
    .filter((key) => all || primary.includes(key) || (run.removed[key] ?? 0) > 0)
    .map((key) => strings.jobs.removed[key](run.removed[key] ?? 0));
}

/** The summary of the history table. */
export function removedSummary(run: JobRun): string {
  if (run.status === "queued" || run.status === "skipped") return "—";
  return removedParts(run).join(", ") || strings.jobs.removedNothing;
}

/** How long a finished run took, in seconds with one decimal; "…" while it runs. */
export function runDuration(run: JobRun): string {
  if (!run.startedAt) return "—";
  if (!run.finishedAt) return "…";
  const ms = Math.max(0, Date.parse(run.finishedAt) - Date.parse(run.startedAt));
  return strings.jobs.seconds((ms / 1000).toFixed(1));
}

/** Whether a run is still waiting or working. */
export const isActive = (run: JobRun | null) =>
  !!run && ["queued", "running", "retrying"].includes(run.status);
