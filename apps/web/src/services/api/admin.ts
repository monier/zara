// Administration routes of the API (plan section 5, Global-ReadWrite). Plan section 5's PATCH
// routes are PUT with the full set of mutable fields. No answer carries key material.

import type { AccountStatus, KeyMaterial } from "./auth";
import { apiRequest } from "./client";

export type Role = "SuperAdmin" | "Standard";

/** One account as the administration shows it. */
export interface AdminUser {
  id: string;
  email: string;
  role: Role;
  status: AccountStatus;
  authMethod: string;
  mustChangePassword: boolean;
  /** The only active SuperAdmin: it cannot be demoted, disabled or deleted. */
  lastAdministrator: boolean;
  createdAt: string;
  lastSignInAt: string | null;
}

export interface Page<T> {
  items: T[];
  page: { skip: number; take: number; total: number };
}

/** Every UI-managed setting (plan section 9.1); sizes in bytes. */
export interface InstanceSettings {
  registration: { autoApprove: boolean };
  limits: { textItemBytes: number; fileBytes: number; vaultBytes: number; itemsPerVault: number };
  vault: { defaultLifetimeHours: number; maxLifetimeHours: number };
  accounts: { retentionDays: number };
}

const session = { session: true };

export const listUsers = (query: { status?: AccountStatus; skip?: number; take?: number } = {}) => {
  const params = new URLSearchParams();
  if (query.status) params.set("status", query.status);
  if (query.skip) params.set("skip", String(query.skip));
  if (query.take) params.set("take", String(query.take));
  const search = params.toString();
  const suffix = search ? `?${search}` : "";
  return apiRequest<Page<AdminUser>>("GET", `/admin/users${suffix}`, undefined, session);
};

export const createUser = (email: string, role: Role, keys: KeyMaterial) =>
  apiRequest<{ user: AdminUser }>("POST", "/admin/users", { email, role, ...keys }, session);

export const updateUser = (
  id: string,
  fields: { email: string; role: Role; status: "active" | "disabled" },
) => apiRequest<{ user: AdminUser }>("PUT", `/admin/users/${id}`, fields, session);

export const approveUser = (id: string) =>
  apiRequest<{ user: AdminUser }>("POST", `/admin/users/${id}/approve`, undefined, session);

export const deleteUser = (id: string) =>
  apiRequest<null>("DELETE", `/admin/users/${id}`, undefined, session);

export const resetPassword = (id: string, keys: KeyMaterial) =>
  apiRequest<{ user: AdminUser }>("POST", `/admin/users/${id}/reset-password`, keys, session);

export const getSettings = () =>
  apiRequest<InstanceSettings>("GET", "/admin/settings", undefined, session);

export const putSettings = (settings: InstanceSettings) =>
  apiRequest<InstanceSettings>("PUT", "/admin/settings", settings, session);

/** What a retention run removed, by kind (plan section 9.2). */
export type RemovedCounts = Partial<
  Record<
    | "vaults"
    | "uploads"
    | "orphanVaultChunks"
    | "orphanItemChunks"
    | "stagingChunks"
    | "sessions"
    | "viewerSessions"
    | "viewerAttempts"
    | "viewerStreams"
    | "viewers"
    | "rateEvents"
    | "oidcStates"
    | "accounts"
    | "registrations",
    number
  >
>;

export type JobKey = "vault-retention" | "account-retention";

/** The kinds of run in the history: the two jobs, and each vault's own expiry job. */
export type JobRunKind = JobKey | "vault-expiry";

export type JobRunStatus =
  "queued" | "running" | "retrying" | "succeeded" | "skipped" | "failed" | "cancelled";

/** One run of a retention job; `id` is its unique run id. */
export interface JobRun {
  id: number;
  job: JobRunKind;
  name: string;
  trigger: "schedule" | "manual";
  requestedBy: string | null;
  status: JobRunStatus;
  attempt: number;
  createdAt: string;
  /** When the run is or was due (a vault expiry run: the vault's expiry). */
  scheduledAt: string;
  startedAt: string | null;
  finishedAt: string | null;
  retentionDays: number | null;
  removed: RemovedCounts;
  error: string | null;
}

/** One retention job with its schedule and state. */
export interface JobDefinition {
  key: JobKey;
  schedule: string;
  enabled: boolean;
  pausedAt: string | null;
  nextRunAt: string | null;
  lastRun: JobRun | null;
  activeRun: JobRun | null;
  retentionDays: number | null;
}

export const listJobs = () =>
  apiRequest<{ jobs: JobDefinition[] }>("GET", "/admin/jobs", undefined, session);

/** Pauses (false) or resumes (true) a job's schedule. Plan section 5's PATCH is PUT. */
export const setJobEnabled = (key: JobKey, enabled: boolean) =>
  apiRequest<{ job: JobDefinition }>("PUT", `/admin/jobs/${key}`, { enabled }, session);

/** Queues a run, or returns the one already waiting or running. */
export const runJobNow = (key: JobKey) =>
  apiRequest<{ run: JobRun; alreadyRunning: boolean }>(
    "POST",
    `/admin/jobs/${key}/run`,
    undefined,
    session,
  );

export const listJobRuns = (query: { skip?: number; take?: number } = {}) => {
  const params = new URLSearchParams();
  if (query.skip) params.set("skip", String(query.skip));
  if (query.take) params.set("take", String(query.take));
  const search = params.toString();
  return apiRequest<Page<JobRun>>(
    "GET",
    `/admin/job-runs${search ? `?${search}` : ""}`,
    undefined,
    session,
  );
};

export const getJobRun = (id: number) =>
  apiRequest<{ run: JobRun }>("GET", `/admin/job-runs/${id}`, undefined, session);

/** A single sign-on provider as the administration sees it: never its client secret. */
export interface OidcProvider {
  id: string;
  name: string;
  issuer: string;
  clientId: string;
  clientSecretSet: boolean;
  enabled: boolean;
  /** Accounts signing in through it: it cannot be removed, nor its issuer changed, while > 0. */
  accounts: number;
}

/** A provider as the administrator edits it; `clientSecret` omitted keeps the stored one. */
export interface OidcProviderFields {
  name: string;
  issuer: string;
  clientId: string;
  clientSecret?: string;
  enabled: boolean;
}

export const listOidcProviders = () =>
  apiRequest<{ providers: OidcProvider[]; redirectUri: string | null }>(
    "GET",
    "/admin/oidc-providers",
    undefined,
    session,
  );

export const createOidcProvider = (fields: OidcProviderFields) =>
  apiRequest<{ provider: OidcProvider }>("POST", "/admin/oidc-providers", fields, session);

export const updateOidcProvider = (id: string, fields: OidcProviderFields) =>
  apiRequest<{ provider: OidcProvider }>("PUT", `/admin/oidc-providers/${id}`, fields, session);

export const deleteOidcProvider = (id: string) =>
  apiRequest<null>("DELETE", `/admin/oidc-providers/${id}`, undefined, session);
