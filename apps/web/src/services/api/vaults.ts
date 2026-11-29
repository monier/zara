// Owner routes of the API (plan section 5). Every byte value is base64url ciphertext, a wrapped key
// or a public salt — never a name, a vault ID, a password or content in clear.

import { apiGetBytes, apiPutBytes, apiRequest } from "./client";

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
  /** 20 failures on the password: this browser must rotate it (the server cannot). */
  rotationPending: boolean;
  /** Set after an automatic rotation until the owner dismisses the notice. */
  autoRotatedAt: string | null;
}

export interface VaultItem {
  id: string;
  type: "text" | "file";
  position: number;
  rev: number;
  encPayload: string;
  state: "ready" | "uploading";
  bytes: number;
  /** File items: chunk count and chunks the server holds. */
  chunkCount?: number;
  chunksReceived?: number;
}

export interface VaultDetail extends VaultSummary {
  encPassword: string;
  pwEpoch: number;
  failedOnEpoch: number;
  /** Open viewer streams ("Viewing now"). */
  viewers: number;
  bytes: number;
  items: VaultItem[];
  /** limits.fileBytes, for the drop area's hint and the check before an upload starts. */
  fileBytesLimit?: number;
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

/** A new password generation, computed here (plan section 3.2); `pwEpoch` is the one replaced. */
export interface RotateBody {
  pwEpoch: number;
  shareSalt: string;
  verifier: string;
  wrappedVkShare: string;
  encPassword: string;
}

export const rotateShare = (id: string, body: RotateBody) =>
  apiRequest<{ vault: VaultDetail }>("POST", `/vaults/${id}/rotate`, body, session);

/** Dismisses the failed-attempts warning or the "changed automatically" notice. */
export const ackVault = (id: string, kind: "attempts" | "autoRotation") =>
  apiRequest<{ vault: VaultDetail }>("POST", `/vaults/${id}/ack`, { kind }, session);

/** The owner stream of a vault (server-sent events, plan section 7). */
export const vaultEventsUrl = (id: string) => `/api/v1/vaults/${id}/events`;

/** Which chunks of a file the server holds (resume). */
export interface UploadState {
  itemId: string;
  state: "ready" | "uploading";
  chunkCount: number;
  received: number[];
}

/** A file item: its sealed manifest and the two numbers the server checks before any chunk. */
export const createFileItem = (
  vaultId: string,
  body: { id: string; encPayload: string; size: number; chunkCount: number },
) =>
  apiRequest<{ item: VaultItem; seq: number }>(
    "POST",
    `/vaults/${vaultId}/items`,
    { ...body, type: "file" },
    session,
  );

export const putChunk = (
  vaultId: string,
  itemId: string,
  index: number,
  ciphertext: Uint8Array<ArrayBuffer>,
  signal?: AbortSignal,
) =>
  apiPutBytes<{ upload: UploadState }>(
    `/vaults/${vaultId}/items/${itemId}/chunks/${index}`,
    ciphertext,
    { ...session, signal },
  );

export const getUpload = (vaultId: string, itemId: string) =>
  apiRequest<{ upload: UploadState }>(
    "GET",
    `/vaults/${vaultId}/items/${itemId}/upload`,
    undefined,
    session,
  );

export const completeFile = (vaultId: string, itemId: string) =>
  apiRequest<{ item: VaultItem; seq: number }>(
    "POST",
    `/vaults/${vaultId}/items/${itemId}/complete`,
    undefined,
    session,
  );

/** The owner downloads a chunk of a complete file. */
export const getOwnerChunk = (
  vaultId: string,
  itemId: string,
  index: number,
  signal?: AbortSignal,
) => apiGetBytes(`/vaults/${vaultId}/items/${itemId}/chunks/${index}`, { ...session, signal });
