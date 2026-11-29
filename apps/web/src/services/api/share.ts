// Viewer routes of the API (plan section 5): no account, addressed by the tag. Only the tag and
// the verifier are sent — never the vault ID or the password.

import { apiGetBytes, apiRequest } from "./client";
import type { VaultItem } from "./vaults";

/** A viewer's standing on a vault, from the server's counters (relative seconds for countdowns). */
export interface AttemptState {
  attemptsLeft: number;
  retryAt: string | null;
  retryInSeconds: number;
  lockedUntil: string | null;
  lockedForSeconds: number;
}

export interface HelloAnswer extends AttemptState {
  shareSalt: string;
  pwEpoch: number;
  /** The vault waits for its owner's browser to change the password. */
  paused: boolean;
}

export interface UnlockAnswer {
  wrappedVkShare: string;
  shareSalt: string;
  pwEpoch: number;
}

export interface SharedVault {
  encName: string;
  expiresAt: string;
  seq: number;
  pwEpoch: number;
  items: VaultItem[];
}

const base = (tag: string) => `/share/${tag}`;

export const hello = (tag: string) => apiRequest<HelloAnswer>("POST", `${base(tag)}/hello`);

export const unlock = (tag: string, body: { pwEpoch: number; verifier: string }) =>
  apiRequest<UnlockAnswer>("POST", `${base(tag)}/unlock`, body);

export const readShare = (tag: string) => apiRequest<{ vault: SharedVault }>("GET", base(tag));

export const readShareItem = (tag: string, itemId: string) =>
  apiRequest<{ item: VaultItem }>("GET", `${base(tag)}/items/${itemId}`);

/** The viewer stream (server-sent events, plan section 7). */
export const shareEventsUrl = (tag: string) => `/api/v1${base(tag)}/events`;

/** A chunk of a complete file of the vault this viewer opened. */
export const getShareChunk = (tag: string, itemId: string, index: number, signal?: AbortSignal) =>
  apiGetBytes(`${base(tag)}/items/${itemId}/chunks/${index}`, { signal });
