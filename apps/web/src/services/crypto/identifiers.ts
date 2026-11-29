// Vault ID and share password (plan constraints 5 and 6) and the short link `/v#<vaultId>`.

import { randomString, type RandomFill } from "./random";

export const VAULT_ID_ALPHABET = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789";
export const VAULT_ID_LENGTH = 8;
export const SHARE_PASSWORD_ALPHABET = "ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789";
export const SHARE_PASSWORD_LENGTH = 6;
export const VIEWER_PATH = "/v";

const VAULT_ID_PATTERN = /^[A-Za-z0-9]{8}$/;
const SHARE_PASSWORD_PATTERN = /^[A-Z0-9]{6}$/;

/** A new vault ID: 8 symbols of `A–Z a–z 0–9`, canonical form (no hyphen). */
export function generateVaultId(fill?: RandomFill): string {
  return randomString(VAULT_ID_ALPHABET, VAULT_ID_LENGTH, fill);
}

/** A new share password: 6 symbols of `A–Z 0–9`. */
export function generateSharePassword(fill?: RandomFill): string {
  return randomString(SHARE_PASSWORD_ALPHABET, SHARE_PASSWORD_LENGTH, fill);
}

/**
 * Canonical vault ID from typed or pasted input: hyphens are dropped wherever they are, then
 * exactly 8 case-sensitive alphanumerics must remain. Anything else (spaces, other characters,
 * wrong length) returns `null`.
 */
export function parseVaultId(input: string): string | null {
  const id = input.replaceAll("-", "");
  return VAULT_ID_PATTERN.test(id) ? id : null;
}

/** Display form `xxxx-xxxx`. Throws for an invalid ID. */
export function formatVaultId(vaultId: string): string {
  const id = parseVaultId(vaultId);
  if (id === null) throw new RangeError("Invalid vault ID");
  return `${id.slice(0, 4)}-${id.slice(4)}`;
}

/**
 * Canonical share password from typed input: surrounding whitespace is trimmed and lower case is
 * accepted (the alphabet has upper case only). Returns `null` unless 6 symbols of `A–Z 0–9` remain.
 */
export function normalizeSharePassword(input: string): string | null {
  const pw = input.trim().toUpperCase();
  return SHARE_PASSWORD_PATTERN.test(pw) ? pw : null;
}

/** `https://<host>/v#xxxx-xxxx`. The ID travels in the fragment, which is never sent to the server. */
export function buildShareLink(origin: string, vaultId: string): string {
  const url = new URL(VIEWER_PATH, origin);
  return `${url.origin}${VIEWER_PATH}#${formatVaultId(vaultId)}`;
}

/** The vault ID from a location fragment (`#Ab3x-9KqT` or `Ab3x-9KqT`), or `null`. */
export function vaultIdFromFragment(fragment: string): string | null {
  return parseVaultId(fragment.startsWith("#") ? fragment.slice(1) : fragment);
}

/** The vault ID of a full share link, or `null` when it is not a `/v#<vaultId>` link. */
export function parseShareLink(link: string): string | null {
  let url: URL;
  try {
    url = new URL(link);
  } catch {
    return null;
  }
  if (url.pathname !== VIEWER_PATH || url.search !== "") return null;
  return vaultIdFromFragment(url.hash);
}
