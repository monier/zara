// Account routes of the API (plan section 5). Byte values travel as base64url strings.

import type { KdfParams } from "../crypto";
import { apiRequest } from "./client";

export interface InstanceConfig {
  instanceSalt: string;
  kdfParams: KdfParams;
  ssoProviders: { id: string; name: string }[];
  /** False on an empty instance: the next registration becomes the administrator. */
  hasAccounts: boolean;
  autoApprove: boolean;
}

export type AccountStatus = "pending" | "active" | "disabled";

/** The signed-in account as the server describes it (AuthUser of the runner's iam-model). */
export interface Account {
  id: string;
  email: string;
  role: string;
  status: AccountStatus;
  authMethod: string;
  mustChangePassword: boolean;
  permissions: string[];
  kdfSalt: string;
  kdfParams: KdfParams;
  wrappedAccountKey: string;
}

export interface KeyMaterial {
  authKey: string;
  kdfSalt: string;
  kdfParams: KdfParams;
  wrappedAccountKey: string;
}

export const getConfig = () => apiRequest<InstanceConfig>("GET", "/config");

export const prelogin = (email: string) =>
  apiRequest<{ kdfSalt: string; kdfParams: KdfParams }>("POST", "/auth/prelogin", { email });

export const register = (email: string, keys: KeyMaterial) =>
  apiRequest<{ account: Account }>("POST", "/auth/register", { email, ...keys });

export const login = (email: string, authKey: string) =>
  apiRequest<{ account: Account }>("POST", "/auth/login", { email, authKey });

export const logout = () => apiRequest<null>("POST", "/auth/logout");

export const me = () =>
  apiRequest<{ account: Account }>("GET", "/auth/me", undefined, { session: true });

export const setKeys = (currentAuthKey: string, keys: KeyMaterial) =>
  apiRequest<{ account: Account }>(
    "PUT",
    "/auth/keys",
    { currentAuthKey, ...keys },
    { session: true },
  );
