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
