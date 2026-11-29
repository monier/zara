// Viewer-side flows (plan sections 3.2, 6.2 and 10). The vault ID comes from the URL fragment (or
// is typed) and never leaves this browser: only the tag derived from it and the verifier derived
// from the password are sent. After unlocking, the vault key is kept as a non-extractable key in
// IndexedDB by tag, so a reload or a browser restart reopens the vault without the password until
// the server refuses the session (expiry, rotation).

import { getConfig } from "./api/auth";
import * as share from "./api/share";
import type { VaultItem } from "./api/vaults";
import {
  assertKdfParams,
  computeVerifier,
  decryptText,
  decryptVaultName,
  deriveLink,
  fromBase64Url,
  keyStore,
  openShare,
  toBase64Url,
  vaultKeyId,
} from "./crypto";

/** A vault ID resolved to what the server knows (the tag) and what it never sees (LS). */
export interface ViewerLink {
  /** Canonical 8-character vault ID — part of every item's AAD. */
  vaultId: string;
  /** base64url of the 16-byte tag. */
  tag: string;
  tagBytes: Uint8Array;
  linkSecret: CryptoKey;
}

/** One Argon2id run (about a second): the tag and the link secret of a vault ID. */
export async function resolveLink(vaultId: string): Promise<ViewerLink> {
  const config = await getConfig();
  assertKdfParams(config.kdfParams);
  const { tag, linkSecret } = await deriveLink(
    vaultId,
    fromBase64Url(config.instanceSalt),
    config.kdfParams,
  );
  return { vaultId, tag: toBase64Url(tag), tagBytes: tag, linkSecret };
}

/** The vault key kept in this browser for this vault, if any. */
export function storedVaultKey(link: ViewerLink): Promise<CryptoKey | undefined> {
  return keyStore.get(vaultKeyId(link.tagBytes)).catch(() => undefined);
}

/** Forgets the vault key (the server refused the session). */
export function forgetVaultKey(link: ViewerLink): Promise<void> {
  return keyStore.delete(vaultKeyId(link.tagBytes)).catch(() => undefined);
}

/**
 * Sends the verifier of `password`; on success unwraps the share copy of the vault key and keeps
 * it (non-extractable) in IndexedDB. Attempt refusals surface as `ApiError` with the state as data.
 */
export async function unlockVault(
  link: ViewerLink,
  password: string,
  greeting: share.HelloAnswer,
): Promise<CryptoKey> {
  const shareSalt = fromBase64Url(greeting.shareSalt);
  const verifier = await computeVerifier(link.linkSecret, password, shareSalt);
  const answer = await share.unlock(link.tag, {
    pwEpoch: greeting.pwEpoch,
    verifier: toBase64Url(verifier),
  });
  const vaultKey = await openShare(
    link.linkSecret,
    password,
    fromBase64Url(answer.shareSalt),
    fromBase64Url(answer.wrappedVkShare),
  );
  await keyStore.put(vaultKeyId(link.tagBytes), vaultKey).catch(() => undefined);
  return vaultKey;
}

/** The decrypted name of a shared vault ("" when it does not authenticate). */
export function openSharedName(vaultKey: CryptoKey, encName: string): Promise<string> {
  return decryptVaultName(vaultKey, fromBase64Url(encName)).catch(() => "");
}

/** A text item's Tiptap JSON, or null when it does not authenticate. */
export function openSharedText(
  vaultKey: CryptoKey,
  vaultId: string,
  item: VaultItem,
): Promise<string | null> {
  return decryptText(vaultKey, fromBase64Url(item.encPayload), {
    vaultId,
    itemId: item.id,
    rev: item.rev,
  }).catch(() => null);
}
