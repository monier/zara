import { useEffect, useState, type ReactNode } from "react";
import { AppHeader } from "../components/AppHeader";
import { FormError } from "../components/FormError";
import { Link } from "../components/Link";
import { StatusPill } from "../components/StatusPill";
import * as api from "../services/api/admin";
import type { Account } from "../services/api/auth";
import { ApiError } from "../services/api/client";
import { errorMessage, strings } from "../strings";
import { isActive, removedParts } from "../utils/jobs";
import { formatWhen } from "../utils/time";

function Row({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="flex flex-wrap justify-between gap-4 border-t border-stone-100 py-2 first:border-0 dark:border-stone-800">
      <dt className="text-stone-600 dark:text-stone-300">{label}</dt>
      <dd className="text-right">{children}</dd>
    </div>
  );
}

const when = (iso: string | null) => (iso ? formatWhen(new Date(iso)) : "—");

/** One run of a retention job (the run id links here from the history), refreshed while active. */
export default function JobRunPage({
  id,
  account,
  onSignOut,
}: {
  id: number;
  account: Account;
  onSignOut: () => void;
}) {
  const [run, setRun] = useState<api.JobRun | null>(null);
  const [error, setError] = useState("");

  useEffect(() => {
    let alive = true;
    let timer: number | undefined;
    const tick = () => {
      api
        .getJobRun(id)
        .then(({ run: current }) => {
          if (!alive) return;
          setRun(current);
          if (isActive(current)) timer = window.setTimeout(tick, 1500);
        })
        .catch((caught: unknown) => {
          if (!alive) return;
          setError(
            caught instanceof ApiError && caught.status === 404
              ? strings.jobs.notFound
              : errorMessage(caught instanceof ApiError ? caught.code : "INTERNAL_SERVER_ERROR"),
          );
        });
    };
    tick();
    return () => {
      alive = false;
      window.clearTimeout(timer);
    };
  }, [id]);

  const removed = run ? removedParts(run, true) : [];
  return (
    <>
      <AppHeader account={account} onSignOut={onSignOut} />
      <main className="mx-auto max-w-3xl px-5 pt-6 pb-16">
        <Link to="/jobs" className="text-sm text-stone-600 dark:text-stone-300">
          {strings.jobs.back}
        </Link>
        <h1 className="mt-2 text-xl font-semibold tracking-tight">{strings.jobs.runTitle(id)}</h1>
        <FormError message={error} />
        {run && (
          <dl className="mt-4 rounded-xl border border-stone-200 bg-white px-4 py-2 text-sm dark:border-stone-800 dark:bg-stone-900">
            <Row label={strings.jobs.detail.name}>{run.name}</Row>
            <Row label={strings.jobs.detail.status}>
              <StatusPill status={run.status} />
            </Row>
            <Row label={strings.jobs.detail.trigger}>
              {strings.jobs.detail.triggers[run.trigger] ?? run.trigger}
            </Row>
            <Row label={strings.jobs.detail.attempt}>{run.attempt}</Row>
            <Row label={strings.jobs.detail.queued}>{when(run.createdAt)}</Row>
            {run.job === "vault-expiry" && (
              <Row label={strings.jobs.detail.due}>{when(run.scheduledAt)}</Row>
            )}
            <Row label={strings.jobs.detail.started}>{when(run.startedAt)}</Row>
            <Row label={strings.jobs.detail.finished}>{when(run.finishedAt)}</Row>
            <Row label={strings.jobs.detail.removed}>
              <ul data-testid="run-detail-removed">
                {removed.map((part) => (
                  <li key={part}>{part}</li>
                ))}
              </ul>
            </Row>
            {run.error && (
              <Row label={strings.jobs.detail.error}>
                <span className="font-mono break-all">{run.error}</span>
              </Row>
            )}
          </dl>
        )}
      </main>
    </>
  );
}
