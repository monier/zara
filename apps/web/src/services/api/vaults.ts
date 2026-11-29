// Owner routes of the API (plan section 5). Every byte value is base64url ciphertext, a wrapped key
// or a public salt — never a name, a vault ID, a password or content in clear.

import { apiRequest } from "./client";

export interface VaultSummary {
  id: string;
  encVaultId: string;
  encName: string;
  wrappedVkOwner: string;
  createdAt: string;
  expiresAt: string;
  /** The latest expiry this vault can be given (its creation + the maximum lifetime, ≤ 7 days). */
  maxExpiresAt: string;
  seq: number;
  itemCount: number;
  failedTotal: number;
  failedAck: number;
}

export interface VaultItem {
  id: string;
  type: "text" | "file";
  position: number;
  rev: number;
  encPayload: string;
  state: "ready" | "uploading";
  bytes: number;
}

export interface VaultDetail extends VaultSummary {
  encPassword: string;
  pwEpoch: number;
  failedOnEpoch: number;
  rotationPending: boolean;
  bytes: number;
  items: VaultItem[];
}

/** What creating a vault sends: the share material of plan section 3.2, all computed here. */
export interface NewVaultBody {
  tag: string;
  encVaultId: string;
  encName: string;
  wrappedVkOwner: string;
  shareSalt: string;
  verifier: string;
  wrappedVkShare: string;
  encPassword: string;
  expiresInHours?: number;
}

const session = { session: true } as const;

export const listVaults = () =>
  apiRequest<{ vaults: VaultSummary[] }>("GET", "/vaults", undefined, session);

export const createVault = (body: NewVaultBody) =>
  apiRequest<{ vault: VaultDetail }>("POST", "/vaults", body, session);

export const getVault = (id: string) =>
  apiRequest<{ vault: VaultDetail }>("GET", `/vaults/${id}`, undefined, session);

export const updateVault = (id: string, body: { encName: string; expiresAt: string }) =>
  apiRequest<{ vault: VaultDetail }>("PUT", `/vaults/${id}`, body, session);

export const deleteVault = (id: string) =>
  apiRequest<null>("DELETE", `/vaults/${id}`, undefined, session);

export const getItem = (vaultId: string, itemId: string) =>
  apiRequest<{ item: VaultItem }>("GET", `/vaults/${vaultId}/items/${itemId}`, undefined, session);

export const createItem = (
  vaultId: string,
  body: { id: string; type: "text"; encPayload: string },
) =>
  apiRequest<{ item: VaultItem; seq: number }>("POST", `/vaults/${vaultId}/items`, body, session);

export const updateItem = (
  vaultId: string,
  itemId: string,
  body: { baseRev: number; encPayload: string },
  options: { keepalive?: boolean } = {},
) =>
  apiRequest<{ item: VaultItem; seq: number }>("PUT", `/vaults/${vaultId}/items/${itemId}`, body, {
    ...session,
    ...options,
  });

export const deleteItem = (vaultId: string, itemId: string) =>
  apiRequest<{ seq: number }>("DELETE", `/vaults/${vaultId}/items/${itemId}`, undefined, session);

export const reorderItems = (vaultId: string, itemIds: string[]) =>
  apiRequest<{ seq: number }>("PUT", `/vaults/${vaultId}/items/order`, { itemIds }, session);

/** The owner stream of a vault (server-sent events, plan section 7). */
export const vaultEventsUrl = (id: string) => `/api/v1/vaults/${id}/events`;
