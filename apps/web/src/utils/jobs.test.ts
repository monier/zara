import { describe, expect, it } from "vitest";
import type { JobRun } from "../services/api/admin";
import { isActive, removedSummary, runDuration } from "./jobs";

const run = (overrides: Partial<JobRun>): JobRun => ({
  id: 1,
  job: "vault-retention",
  name: "Vault retention — delete expired vaults",
  trigger: "manual",
  requestedBy: null,
  status: "succeeded",
  attempt: 1,
  createdAt: "2026-11-29T10:00:00Z",
  scheduledAt: "2026-11-29T10:00:00Z",
  startedAt: "2026-11-29T10:00:00Z",
  finishedAt: "2026-11-29T10:00:01.3Z",
  retentionDays: null,
  removed: {},
  error: null,
  ...overrides,
});

describe("jobs formatting", () => {
  it("names the job's primary counts, then any other non-zero one", () => {
    expect(removedSummary(run({ removed: { vaults: 2, uploads: 1 } }))).toBe(
      "2 vaults, 1 abandoned upload",
    );
    expect(removedSummary(run({ removed: { sessions: 3 } }))).toBe(
      "0 vaults, 0 abandoned uploads, 3 expired sessions",
    );
    expect(
      removedSummary(run({ job: "account-retention", removed: { accounts: 1, vaults: 2 } })),
    ).toBe("2 vaults, 1 account, 0 stale registrations");
    expect(removedSummary(run({ status: "queued" }))).toBe("—");
  });

  it("names the one vault a vault expiry run removed, or none when it found nothing to do", () => {
    const expiry = { job: "vault-expiry" as const, name: "Vault expiry — delete vault 1a2b3c4d" };
    expect(removedSummary(run({ ...expiry, removed: { vaults: 1 } }))).toBe("1 vault");
    expect(removedSummary(run({ ...expiry, removed: {} }))).toBe("0 vaults");
    expect(removedSummary(run({ ...expiry, status: "skipped" }))).toBe("—");
  });

  it("formats durations and activity", () => {
    expect(runDuration(run({}))).toBe("1.3 s");
    expect(runDuration(run({ finishedAt: null }))).toBe("…");
    expect(isActive(run({ status: "running" }))).toBe(true);
    expect(isActive(run({}))).toBe(false);
    expect(isActive(null)).toBe(false);
  });
});
