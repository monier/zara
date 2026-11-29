import { useCallback, useEffect, useRef, useState } from "react";
import { AppHeader } from "../components/AppHeader";
import { Button } from "../components/Button";
import { FormError } from "../components/FormError";
import { Link } from "../components/Link";
import { StatusPill } from "../components/StatusPill";
import * as api from "../services/api/admin";
import type { Account } from "../services/api/auth";
import { ApiError } from "../services/api/client";
import { errorMessage, strings } from "../strings";
import { isActive, removedSummary, runDuration } from "../utils/jobs";
import { formatWhen } from "../utils/time";

const PAGE = 50;
/** Refresh while a run is under way, and slowly otherwise (scheduled runs appear by themselves). */
const ACTIVE_REFRESH_MS = 1500;
const IDLE_REFRESH_MS = 10_000;

const failure = (caught: unknown) =>
  errorMessage(caught instanceof ApiError ? caught.code : "INTERNAL_SERVER_ERROR");

const when = (iso: string | null) => (iso ? formatWhen(new Date(iso)) : strings.jobs.never);

function JobCard({
  job,
  busy,
  onToggle,
  onRun,
}: {
  job: api.JobDefinition;
  busy: boolean;
  onToggle: (enabled: boolean) => void;
  onRun: () => void;
}) {
  const name = strings.jobs.names[job.key] ?? job.key;
  const id = `job-${job.key}`;
  const running = isActive(job.activeRun);
  return (
    <section
      aria-labelledby={id}
      data-testid="job-card"
      data-job={job.key}
      className="rounded-xl border border-stone-200 bg-white p-4 dark:border-stone-800 dark:bg-stone-900"
    >
      <div className="flex items-center justify-between gap-3">
        <h2 id={id} className="text-base font-semibold">
          {name}
        </h2>
        <input
          type="checkbox"
          role="switch"
          aria-label={strings.jobs.enable(name)}
          checked={job.enabled}
          aria-busy={busy}
          // Not disabled while saving: a disabled control drops the keyboard focus.
          onChange={(e) => {
            if (!busy) onToggle(e.target.checked);
          }}
          className="size-5 accent-teal-700 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-teal-700 dark:accent-teal-400"
        />
      </div>
      <p className="mt-1 text-sm text-stone-600 dark:text-stone-300">
        {strings.jobs.descriptions[job.key]?.(job.retentionDays ?? 0)}
      </p>
      <dl className="mt-3 text-sm">
        <div className="flex justify-between gap-4 border-t border-stone-100 py-1.5 dark:border-stone-800">
          <dt className="text-stone-600 dark:text-stone-300">{strings.jobs.schedule}</dt>
          <dd>{strings.jobs.schedules[job.schedule] ?? job.schedule}</dd>
        </div>
        <div className="flex justify-between gap-4 border-t border-stone-100 py-1.5 dark:border-stone-800">
          <dt className="text-stone-600 dark:text-stone-300">{strings.jobs.nextRun}</dt>
          <dd data-testid="next-run">{job.enabled ? when(job.nextRunAt) : strings.jobs.paused}</dd>
        </div>
        <div className="flex justify-between gap-4 border-t border-stone-100 py-1.5 dark:border-stone-800">
          <dt className="text-stone-600 dark:text-stone-300">{strings.jobs.lastRun}</dt>
          <dd>
            {job.lastRun
              ? when(job.lastRun.finishedAt ?? job.lastRun.createdAt)
              : strings.jobs.never}
          </dd>
        </div>
      </dl>
      <Button className="mt-2 text-sm" disabled={busy || running} onClick={onRun}>
        {running ? strings.jobs.running : strings.jobs.runNow}
      </Button>
    </section>
  );
}

/**
 * The retention jobs (mockup tab "Jobs", Global-ReadWrite only): each job with its schedule, a
 * pause switch and "Run now", then the run history. Everything is read from the server, which
 * reads PostgreSQL, so every instance shows the same.
 */
export default function JobsPage({
  account,
  onSignOut,
}: {
  account: Account;
  onSignOut: () => void;
}) {
  const [jobs, setJobs] = useState<api.JobDefinition[] | null>(null);
  const [runs, setRuns] = useState<api.JobRun[]>([]);
  const [total, setTotal] = useState(0);
  const [shown, setShown] = useState(PAGE);
  const [busy, setBusy] = useState<string | null>(null);
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");
  const timer = useRef<number | undefined>(undefined);

  const load = useCallback(async () => {
    const [defs, page] = await Promise.all([api.listJobs(), api.listJobRuns({ take: shown })]);
    setJobs(defs.jobs);
    setRuns(page.items);
    setTotal(page.page.total);
    return defs.jobs.some((j) => isActive(j.activeRun)) || page.items.some((r) => isActive(r));
  }, [shown]);

  useEffect(() => {
    let alive = true;
    const tick = () => {
      load()
        .then((active) => {
          if (!alive) return;
          setError("");
          timer.current = window.setTimeout(tick, active ? ACTIVE_REFRESH_MS : IDLE_REFRESH_MS);
        })
        .catch((caught: unknown) => {
          if (!alive) return;
          setError(failure(caught));
          timer.current = window.setTimeout(tick, IDLE_REFRESH_MS);
        });
    };
    tick();
    return () => {
      alive = false;
      window.clearTimeout(timer.current);
    };
  }, [load]);

  const refreshSoon = () => {
    window.clearTimeout(timer.current);
    timer.current = window.setTimeout(() => {
      load()
        .then((active) => {
          timer.current = window.setTimeout(
            () => void load(),
            active ? ACTIVE_REFRESH_MS : IDLE_REFRESH_MS,
          );
        })
        .catch((caught: unknown) => setError(failure(caught)));
    }, 0);
  };

  const toggle = async (job: api.JobDefinition, enabled: boolean) => {
    setBusy(job.key);
    setError("");
    try {
      const { job: updated } = await api.setJobEnabled(job.key, enabled);
      setJobs((current) => current?.map((j) => (j.key === updated.key ? updated : j)) ?? null);
    } catch (caught) {
      setError(failure(caught));
    } finally {
      setBusy(null);
    }
  };

  const run = async (job: api.JobDefinition) => {
    setBusy(job.key);
    setError("");
    try {
      const out = await api.runJobNow(job.key);
      setNotice(
        out.alreadyRunning ? strings.jobs.alreadyRunning : strings.jobs.started(out.run.id),
      );
      setJobs(
        (current) =>
          current?.map((j) => (j.key === job.key ? { ...j, activeRun: out.run } : j)) ?? null,
      );
      refreshSoon();
    } catch (caught) {
      setError(failure(caught));
    } finally {
      setBusy(null);
    }
  };

  return (
    <>
      <AppHeader account={account} onSignOut={onSignOut} />
      <main className="mx-auto max-w-5xl px-5 pt-6 pb-16">
        <h1 className="text-xl font-semibold tracking-tight">{strings.jobs.title}</h1>
        <div className="mt-4 grid gap-4 md:grid-cols-2" aria-busy={!jobs}>
          {jobs?.map((job) => (
            <JobCard
              key={job.key}
              job={job}
              busy={busy === job.key}
              onToggle={(enabled) => void toggle(job, enabled)}
              onRun={() => void run(job)}
            />
          ))}
        </div>
        <div className="mt-3">
          <FormError message={error} />
          <p role="status" className="min-h-5 text-sm text-stone-600 dark:text-stone-300">
            {notice}
          </p>
        </div>

        <h2 className="mt-4 text-base font-semibold">{strings.jobs.history}</h2>
        <div className="mt-2 overflow-x-auto rounded-xl border border-stone-200 bg-white dark:border-stone-800 dark:bg-stone-900">
          <table className="w-full border-collapse text-left text-sm" aria-busy={!jobs}>
            <caption className="sr-only">{strings.jobs.history}</caption>
            <thead className="border-b border-stone-200 text-xs tracking-wide text-stone-600 uppercase dark:border-stone-800 dark:text-stone-300">
              <tr>
                {Object.values(strings.jobs.columns).map((label) => (
                  <th key={label} scope="col" className="px-3 py-2 font-semibold">
                    {label}
                  </th>
                ))}
              </tr>
            </thead>
            <tbody>
              {runs.length === 0 && jobs && (
                <tr>
                  <td colSpan={6} className="px-3 py-3 text-stone-600 dark:text-stone-300">
                    {strings.jobs.noRuns}
                  </td>
                </tr>
              )}
              {runs.map((r) => (
                <tr
                  key={r.id}
                  data-testid="run-row"
                  data-run={r.id}
                  data-job={r.job}
                  className="border-b border-stone-100 last:border-0 dark:border-stone-800"
                >
                  <td className="px-3 py-2 font-mono text-stone-600 dark:text-stone-300">
                    <Link
                      to={`/jobs/runs/${r.id}`}
                      aria-label={strings.jobs.openRun(r.id)}
                      className="underline"
                    >
                      {strings.jobs.runLabel(r.id)}
                    </Link>
                  </td>
                  <td className="px-3 py-2">{r.name}</td>
                  <td className="px-3 py-2">
                    <StatusPill status={r.status} />
                  </td>
                  <td className="px-3 py-2 text-stone-600 dark:text-stone-300">
                    {r.startedAt ? formatWhen(new Date(r.startedAt)) : "—"}
                  </td>
                  <td className="px-3 py-2 text-stone-600 dark:text-stone-300">{runDuration(r)}</td>
                  <td
                    data-testid="run-removed"
                    className="px-3 py-2 text-stone-600 dark:text-stone-300"
                  >
                    {removedSummary(r)}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
        {runs.length < total && (
          <Button className="mt-3 text-sm" onClick={() => setShown((n) => n + PAGE)}>
            {strings.jobs.loadMore}
          </Button>
        )}
      </main>
    </>
  );
}
