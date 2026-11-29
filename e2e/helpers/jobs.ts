import { expect, type APIResponse } from "@playwright/test";
import { AdminApi } from "./admin";
import { query } from "./db";

// The retention jobs as the e2e suite drives them (plan section 9.2). Nothing here waits real
// minutes or days: runs are started with "Run now", and time is moved by setting the stored
// timestamps of the rows a scenario created (a vault's life, an account's last sign-in). Scenarios
// that count what a run removed pause the vault job's schedule first, so no scheduled run takes
// their rows, and resume it at the end.

export type JobKey = "vault-retention" | "account-retention";

export interface JobRun {
  id: number;
  job: JobKey;
  name: string;
  trigger: "schedule" | "manual";
  status: "queued" | "running" | "retrying" | "succeeded" | "skipped" | "failed" | "cancelled";
  attempt: number;
  retentionDays: number | null;
  removed: Record<string, number>;
  error: string | null;
}

export interface JobDefinition {
  key: JobKey;
  schedule: string;
  enabled: boolean;
  nextRunAt: string | null;
  lastRun: JobRun | null;
  activeRun: JobRun | null;
  retentionDays: number | null;
}

/** Every job route, for the permission scenario. */
export const JOB_ROUTES: { method: "GET" | "POST" | "PUT"; url: string; data?: unknown }[] = [
  { method: "GET", url: "/api/v1/admin/jobs" },
  { method: "PUT", url: "/api/v1/admin/jobs/vault-retention", data: { enabled: false } },
  { method: "POST", url: "/api/v1/admin/jobs/vault-retention/run" },
  { method: "GET", url: "/api/v1/admin/job-runs" },
  { method: "GET", url: "/api/v1/admin/job-runs/1" },
];

async function data<T>(response: APIResponse): Promise<T> {
  if (!response.ok()) {
    throw new Error(`${response.url()} answered ${response.status()}: ${await response.text()}`);
  }
  return (await response.json()).data as T;
}

/** The job administration through a SuperAdmin's session. */
export class JobsApi {
  constructor(readonly admin: AdminApi) {}

  async definitions(): Promise<JobDefinition[]> {
    return (
      await data<{ jobs: JobDefinition[] }>(await this.admin.call("GET", "/api/v1/admin/jobs"))
    ).jobs;
  }

  async definition(key: JobKey): Promise<JobDefinition> {
    const found = (await this.definitions()).find((d) => d.key === key);
    if (!found) throw new Error(`no job ${key}`);
    return found;
  }

  async setEnabled(key: JobKey, enabled: boolean): Promise<JobDefinition> {
    return (
      await data<{ job: JobDefinition }>(
        await this.admin.call("PUT", `/api/v1/admin/jobs/${key}`, { enabled }),
      )
    ).job;
  }

  async runNow(key: JobKey): Promise<{ run: JobRun; alreadyRunning: boolean }> {
    const response = await this.admin.call("POST", `/api/v1/admin/jobs/${key}/run`);
    expect(response.status(), await response.text()).toBe(202);
    return data(response);
  }

  async run(id: number): Promise<JobRun> {
    return (
      await data<{ run: JobRun }>(await this.admin.call("GET", `/api/v1/admin/job-runs/${id}`))
    ).run;
  }

  async runs(): Promise<JobRun[]> {
    return (
      await data<{ items: JobRun[] }>(
        await this.admin.call("GET", "/api/v1/admin/job-runs?take=200"),
      )
    ).items;
  }

  /** Waits until run `id` is `status`; returns it. */
  async waitRun(id: number, status: JobRun["status"] = "succeeded", timeout = 30_000) {
    let last: JobRun | undefined;
    await expect
      .poll(
        async () => {
          last = await this.run(id);
          return last.status;
        },
        { timeout, intervals: [200, 300, 500] },
      )
      .toBe(status);
    return last as JobRun;
  }

  /** Waits until no run of `key` is waiting or running (a scheduled one may just have started). */
  async waitIdle(key: JobKey, timeout = 30_000) {
    await expect
      .poll(async () => (await this.definition(key)).activeRun, { timeout, intervals: [300] })
      .toBeNull();
  }

  /** Runs `key` now on a quiet instance and returns the finished run. */
  async runToEnd(key: JobKey): Promise<JobRun> {
    await this.waitIdle(key);
    const { run, alreadyRunning } = await this.runNow(key);
    expect(alreadyRunning, "nothing else was running").toBe(false);
    return this.waitRun(run.id);
  }

  /** Pauses the vault job's schedule around `body`, so counts are the scenario's own. */
  async withVaultJobPaused<T>(body: () => Promise<T>): Promise<T> {
    await this.setEnabled("vault-retention", false);
    try {
      await this.waitIdle("vault-retention");
      return await body();
    } finally {
      await this.setEnabled("vault-retention", true);
    }
  }
}

/**
 * Moves a vault's life `offset` into the past, as time passing would: its creation, its ceiling
 * and its expiry all shift together (the ceiling stays creation + its maximum lifetime).
 */
export async function shiftVaultBack(serverVaultId: string, offset: string): Promise<void> {
  await query(
    `UPDATE vaults SET created_at = created_at - $2::interval, max_expires_at = max_expires_at - $2::interval,
            expires_at = expires_at - $2::interval WHERE id = $1`,
    [serverVaultId, offset],
  );
}

/** Makes a vault expired a second ago (its ceiling with it), as if its time had come. */
export async function expireVault(serverVaultId: string): Promise<void> {
  await query(
    `UPDATE vaults SET created_at = LEAST(created_at, now() - interval '1 hour'),
            max_expires_at = now() - interval '1 second', expires_at = now() - interval '1 second'
      WHERE id = $1`,
    [serverVaultId],
  );
}

/** Sets an account's last sign-in `days` ago (null = never signed in, created `days` ago). */
export async function setInactiveFor(email: string, days: number, neverSignedIn = false) {
  await query(
    neverSignedIn
      ? `UPDATE users SET created_at = now() - make_interval(days => $2::int), last_sign_in_at = NULL WHERE email = $1`
      : `UPDATE users SET created_at = LEAST(created_at, now() - make_interval(days => $2::int)),
                last_sign_in_at = now() - make_interval(days => $2::int) WHERE email = $1`,
    [email, days],
  );
}

/** Whether an account still exists. */
export async function accountExists(email: string): Promise<boolean> {
  return (await query("SELECT 1 FROM users WHERE email = $1", [email])).length === 1;
}

/** Whether a vault row (expired or not) still exists. */
export async function vaultRowExists(serverVaultId: string): Promise<boolean> {
  return (await query("SELECT 1 FROM vaults WHERE id = $1", [serverVaultId])).length === 1;
}

/**
 * What River's elected leader inserts when a scheduled tick comes: a run with trigger "schedule".
 * Used to show a paused job does nothing on schedule without waiting for the next minute.
 */
export async function insertScheduledTick(key: JobKey): Promise<number> {
  const rows = await query<{ id: string }>(
    `INSERT INTO river_job (args, kind, max_attempts, queue) VALUES ('{"trigger":"schedule"}', $1, 5, 'retention')
     RETURNING id`,
    [key],
  );
  return Number(rows[0].id);
}

/**
 * A run an instance left behind when it died in the middle: still "running", last attempted an
 * hour ago by a client that no longer exists, with the count it had recorded. River's rescuer on
 * the elected leader hands it to a live instance (every 30 s, runs older than 15 minutes).
 */
export async function insertStrandedRun(key: JobKey, output: unknown): Promise<number> {
  const rows = await query<{ id: string }>(
    `INSERT INTO river_job (args, kind, max_attempts, queue, state, attempt, attempted_at, attempted_by, metadata, created_at, scheduled_at)
     VALUES ('{"trigger":"manual"}', $1, 5, 'retention', 'running', 1, now() - interval '1 hour', '{e2e-dead-instance}',
             jsonb_build_object('output', $2::jsonb), now() - interval '1 hour', now() - interval '1 hour')
     RETURNING id`,
    [key, JSON.stringify(output)],
  );
  return Number(rows[0].id);
}
