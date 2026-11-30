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
  /** "password" or "oidc" (single sign-on). */
  authMethod: string;
  mustChangePassword: boolean;
  permissions: string[];
  kdfSalt: string;
  kdfParams: KdfParams;
  /** Empty for a single sign-on account that has not set its encryption passphrase yet. */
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

/**
 * Sets or re-wraps the account key. `currentAuthKey` proves the current password or passphrase;
 * it is omitted only for a single sign-on account's first passphrase.
 */
export const setKeys = (currentAuthKey: string | undefined, keys: KeyMaterial) =>
  apiRequest<{ account: Account }>(
    "PUT",
    "/auth/keys",
    currentAuthKey === undefined ? keys : { currentAuthKey, ...keys },
    { session: true },
  );

/** Where the browser goes to sign in with a provider: a full navigation, never a fetch. */
export const ssoStartPath = (providerId: string) =>
  `/api/v1/auth/oidc/${encodeURIComponent(providerId)}/start`;
