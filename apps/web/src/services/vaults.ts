// Owner-side vault flows (plan sections 3.2 and 3.3): every key is derived or unwrapped here, and
// only ciphertext, wrapped keys, the tag and the verifier are sent. The vault ID and the share
// password never leave this browser in clear; the owner's copies are sealed under the vault key.

import { ApiError } from "./api/client";
import { getConfig } from "./api/auth";
import * as api from "./api/vaults";
import {
  ACCOUNT_KEY_ID,
  assertKdfParams,
  createShareMaterial,
  createVaultKey,
  decryptPasswordCopy,
  decryptText,
  decryptVaultIdCopy,
  decryptVaultName,
  deriveLink,
  encryptPasswordCopy,
  encryptText,
  encryptVaultIdCopy,
  encryptVaultName,
  fromBase64Url,
  generateSharePassword,
  generateVaultId,
  keyStore,
  openVaultKey,
  openVaultKeyForRotation,
  toBase64Url,
} from "./crypto";

/** The name a new vault gets (encrypted like any other). */
export const DEFAULT_VAULT_NAME = "Untitled vault";

/** An empty Tiptap document: the first text block of a new vault. */
export const EMPTY_DOCUMENT = JSON.stringify({ type: "doc", content: [{ type: "paragraph" }] });

/** How many fresh vault IDs to try when the server reports the tag is taken. */
const TAG_ATTEMPTS = 3;

export class MissingAccountKeyError extends Error {
  constructor() {
    super("The account key is not in this browser.");
    this.name = "MissingAccountKeyError";
  }
}

/** The account key (non-extractable) kept in this browser since sign-in. */
export async function accountKey(): Promise<CryptoKey> {
  const key = await keyStore.get(ACCOUNT_KEY_ID);
  if (!key) throw new MissingAccountKeyError();
  return key;
}

/** A vault opened in this browser: its key and the owner's decrypted copies. */
export interface OpenedVault {
  vaultKey: CryptoKey;
  /** The vault ID exactly as shared, hyphens included — also part of every item's AAD. */
  vaultId: string;
  password: string;
  name: string;
}

/** Unwraps the vault key with the account key and decrypts the name, the vault ID and (detail) the password. */
export async function openVault(
  vault: api.VaultSummary & { encPassword?: string },
  uk?: CryptoKey,
): Promise<OpenedVault> {
  const vaultKey = await openVaultKey(
    uk ?? (await accountKey()),
    fromBase64Url(vault.wrappedVkOwner),
  );
  const [vaultId, name, password] = await Promise.all([
    decryptVaultIdCopy(vaultKey, fromBase64Url(vault.encVaultId)),
    decryptVaultName(vaultKey, fromBase64Url(vault.encName)),
    vault.encPassword
      ? decryptPasswordCopy(vaultKey, fromBase64Url(vault.encPassword))
      : Promise.resolve(""),
  ]);
  return { vaultKey, vaultId, password, name };
}

/**
 * Creates a vault with its link and password from its first second (plan section 3.2): a random
 * vault ID and password, a new vault key wrapped under the account key, the tag and share material
 * derived from the ID (one Argon2id run), and the owner's sealed copies. A tag collision draws
 * another ID. The vault starts with one empty text block.
 */
export async function createVault(): Promise<api.VaultDetail> {
  const uk = await accountKey();
  const config = await getConfig();
  assertKdfParams(config.kdfParams);
  const instanceSalt = fromBase64Url(config.instanceSalt);
  for (let attempt = 1; ; attempt += 1) {
    const vaultId = generateVaultId();
    const password = generateSharePassword();
    const { vaultKey, wrappedVaultKey, extractableVaultKey } = await createVaultKey(uk);
    const { tag, linkSecret } = await deriveLink(vaultId, instanceSalt, config.kdfParams);
    const share = await createShareMaterial(linkSecret, password, extractableVaultKey);
    const [encVaultId, encPassword, encName] = await Promise.all([
      encryptVaultIdCopy(vaultKey, vaultId),
      encryptPasswordCopy(vaultKey, password),
      encryptVaultName(vaultKey, DEFAULT_VAULT_NAME),
    ]);
    try {
      const { vault } = await api.createVault({
        tag: toBase64Url(tag),
        encVaultId: toBase64Url(encVaultId),
        encName: toBase64Url(encName),
        wrappedVkOwner: toBase64Url(wrappedVaultKey),
        shareSalt: toBase64Url(share.shareSalt),
        verifier: toBase64Url(share.verifier),
        wrappedVkShare: toBase64Url(share.wrappedVK),
        encPassword: toBase64Url(encPassword),
      });
      await createTextItem(vault.id, vaultKey, vaultId, EMPTY_DOCUMENT);
      return vault;
    } catch (error) {
      if (error instanceof ApiError && error.code === "TAG_TAKEN" && attempt < TAG_ATTEMPTS)
        continue;
      throw error;
    }
  }
}

/** Seals a text item for revision `rev` (AAD = vault ID ‖ item ID ‖ rev). */
export async function sealText(
  vaultKey: CryptoKey,
  vaultId: string,
  itemId: string,
  rev: number,
  documentJson: string,
): Promise<string> {
  return toBase64Url(await encryptText(vaultKey, documentJson, { vaultId, itemId, rev }));
}

/** Opens a text item; throws `DecryptionError` when it was tampered with or bound elsewhere. */
export async function openText(
  vaultKey: CryptoKey,
  vaultId: string,
  item: api.VaultItem,
): Promise<string> {
  return decryptText(vaultKey, fromBase64Url(item.encPayload), {
    vaultId,
    itemId: item.id,
    rev: item.rev,
  });
}

/** Appends a text block under an id chosen here (its ciphertext is bound to it, at revision 1). */
export async function createTextItem(
  serverVaultId: string,
  vaultKey: CryptoKey,
  vaultId: string,
  documentJson: string,
) {
  const id = crypto.randomUUID();
  const encPayload = await sealText(vaultKey, vaultId, id, 1, documentJson);
  return api.createItem(serverVaultId, { id, type: "text", encPayload });
}

/** Saves a text block as the revision after `baseRev`. */
export async function saveTextItem(
  serverVaultId: string,
  vaultKey: CryptoKey,
  vaultId: string,
  itemId: string,
  baseRev: number,
  documentJson: string,
  options: { keepalive?: boolean } = {},
) {
  const encPayload = await sealText(vaultKey, vaultId, itemId, baseRev + 1, documentJson);
  return api.updateItem(serverVaultId, itemId, { baseRev, encPayload }, options);
}

/** Renames the vault, keeping its expiry (the route replaces both). */
export async function renameVault(
  vault: api.VaultDetail,
  vaultKey: CryptoKey,
  name: string,
): Promise<api.VaultDetail> {
  const encName = toBase64Url(await encryptVaultName(vaultKey, name));
  return (await api.updateVault(vault.id, { encName, expiresAt: vault.expiresAt })).vault;
}

/** Changes the expiry, keeping the name. */
export async function changeExpiry(
  vault: api.VaultDetail,
  expiresAt: Date,
): Promise<api.VaultDetail> {
  return (
    await api.updateVault(vault.id, { encName: vault.encName, expiresAt: expiresAt.toISOString() })
  ).vault;
}

/**
 * The link secret of a vault, derived once per page life (one Argon2id run) and kept in memory
 * only — never persisted.
 */
const linkSecrets = new Map<string, Promise<CryptoKey>>();

function linkSecretFor(serverVaultId: string, vaultId: string): Promise<CryptoKey> {
  let secret = linkSecrets.get(serverVaultId);
  if (!secret) {
    secret = getConfig().then((config) => {
      assertKdfParams(config.kdfParams);
      return deriveLink(vaultId, fromBase64Url(config.instanceSalt), config.kdfParams).then(
        (keys) => keys.linkSecret,
      );
    });
    secret.catch(() => linkSecrets.delete(serverVaultId));
    linkSecrets.set(serverVaultId, secret);
  }
  return secret;
}

/**
 * Rotates the share password (plan sections 3.2 and 6.2): a new random password, a new share salt,
 * verifier and wrapped copy of the same vault key — the content is not re-encrypted. The server
 * revokes every viewer session. Used by the Rotate button and by the automatic rotation the
 * server asks for after 20 failures (it cannot rotate itself: it never knows a password).
 */
export async function rotateSharePassword(
  vault: api.VaultDetail,
  opened: OpenedVault,
): Promise<{ vault: api.VaultDetail; password: string }> {
  const uk = await accountKey();
  const [extractable, linkSecret] = await Promise.all([
    openVaultKeyForRotation(uk, fromBase64Url(vault.wrappedVkOwner)),
    linkSecretFor(vault.id, opened.vaultId),
  ]);
  const password = generateSharePassword();
  const share = await createShareMaterial(linkSecret, password, extractable);
  const encPassword = await encryptPasswordCopy(opened.vaultKey, password);
  const { vault: updated } = await api.rotateShare(vault.id, {
    pwEpoch: vault.pwEpoch,
    shareSalt: toBase64Url(share.shareSalt),
    verifier: toBase64Url(share.verifier),
    wrappedVkShare: toBase64Url(share.wrappedVK),
    encPassword: toBase64Url(encPassword),
  });
  return { vault: updated, password };
}

/** Performs the automatic rotations the server asked for, e.g. when the owner opens the app. */
export async function rotatePendingVaults(vaults: api.VaultSummary[]): Promise<number> {
  let done = 0;
  for (const summary of vaults.filter((v) => v.rotationPending)) {
    try {
      const { vault } = await api.getVault(summary.id);
      if (!vault.rotationPending) continue;
      await rotateSharePassword(vault, await openVault(vault));
      done += 1;
    } catch {
      // another tab rotated first, or the vault is gone: the vault page retries on open
    }
  }
  return done;
}
