// Account keys (plan section 3.1) and the AES-256-GCM key wrap used for every stored key.
//
// Wrapped layout: nonce (12) ‖ AES-GCM(wrappingKey, raw 32-byte key) ‖ tag (16) = 60 bytes, with a
// purpose label as AAD so a wrapped key cannot be replayed into a different slot.

import { argon2id, type KdfParams } from "./argon2";
import { concatBytes, lengthPrefixed, utf8, type Bytes } from "./encoding";
import {
  DATA_KEY_USAGES,
  DecryptionError,
  KEY_LENGTH,
  NONCE_LENGTH,
  TAG_LENGTH,
  WRAPPING_KEY_USAGES,
  generateKeyBytes,
  hkdfAesKey,
  hkdfBytes,
  importAesKey,
  seal,
} from "./primitives";
import { randomBytes } from "./random";

/** HKDF labels of plan section 3. */
export const LABELS = Object.freeze({
  auth: "zara/auth",
  kek: "zara/kek",
  tag: "zara/tag",
  link: "zara/link",
  shareAuth: "zara/share-auth",
  shareWrap: "zara/share-wrap",
});

/** AAD purpose labels of the key wraps (not named by the plan; see recommendations). */
export const WRAP_PURPOSE = Object.freeze({
  accountKey: "zara/wrap/account-key",
  vaultKeyOwner: "zara/wrap/vault-key/owner",
  vaultKeyShare: "zara/wrap/vault-key/share",
});
export type WrapPurpose = (typeof WRAP_PURPOSE)[keyof typeof WRAP_PURPOSE];

export const WRAPPED_KEY_LENGTH = NONCE_LENGTH + KEY_LENGTH + TAG_LENGTH;
export const SALT_LENGTH = 16;

/** A fresh random 16-byte salt (account `kdfSalt`, `shareSalt`, `instanceSalt`). */
export function generateSalt(): Bytes {
  return randomBytes(SALT_LENGTH);
}

// ── Wrap / unwrap ───────────────────────────────────────────────────────────────

/** Wraps raw key bytes under `wrappingKey` (needs the `encrypt` usage). */
export async function wrapKeyBytes(
  wrappingKey: CryptoKey,
  raw: Uint8Array,
  purpose: WrapPurpose,
): Promise<Bytes> {
  if (raw.length !== KEY_LENGTH) throw new RangeError("Only 32-byte keys are wrapped");
  return seal(wrappingKey, raw, lengthPrefixed(purpose));
}

/** Wraps an extractable AES key under `wrappingKey` (needs the `wrapKey` usage). */
export async function wrapCryptoKey(
  wrappingKey: CryptoKey,
  key: CryptoKey,
  purpose: WrapPurpose,
): Promise<Bytes> {
  if (!key.extractable) throw new TypeError("Only an extractable key can be re-wrapped");
  const nonce = randomBytes(NONCE_LENGTH);
  const ct = await globalThis.crypto.subtle.wrapKey("raw", key, wrappingKey, {
    name: "AES-GCM",
    iv: nonce,
    additionalData: lengthPrefixed(purpose),
    tagLength: 128,
  });
  return concatBytes(nonce, new Uint8Array(ct));
}

/**
 * Unwraps a 60-byte wrapped key into an AES-256-GCM `CryptoKey` without the raw bytes passing
 * through script memory. Throws `DecryptionError` for a wrong key, purpose or any tampering.
 */
export async function unwrapKey(
  wrappingKey: CryptoKey,
  wrapped: Uint8Array,
  purpose: WrapPurpose,
  options: { extractable: boolean; usages: KeyUsage[] },
): Promise<CryptoKey> {
  if (wrapped.length !== WRAPPED_KEY_LENGTH) throw new DecryptionError();
  let key: CryptoKey;
  try {
    key = await globalThis.crypto.subtle.unwrapKey(
      "raw",
      wrapped.slice(NONCE_LENGTH),
      wrappingKey,
      {
        name: "AES-GCM",
        iv: wrapped.slice(0, NONCE_LENGTH),
        additionalData: lengthPrefixed(purpose),
        tagLength: 128,
      },
      { name: "AES-GCM" },
      options.extractable,
      options.usages,
    );
  } catch {
    throw new DecryptionError();
  }
  if ((key.algorithm as AesKeyAlgorithm).length !== 256) throw new DecryptionError();
  return key;
}

// ── Account keys ────────────────────────────────────────────────────────────────

export interface AccountKeys {
  /** `AK = HKDF(MK, "zara/auth")`, 32 bytes — sent at sign-in; the server stores Argon2id(AK). */
  authKey: Bytes;
  /** `KEK = HKDF(MK, "zara/kek")` — non-extractable; wraps and unwraps the account key. */
  kek: CryptoKey;
}

/**
 * `MK = Argon2id(NFC(passphrase), kdfSalt)`, then `AK` and `KEK` by HKDF-SHA-256 (empty salt).
 * `MK` is wiped before returning.
 */
export async function deriveAccountKeys(
  passphrase: string,
  salt: Uint8Array,
  params: KdfParams,
): Promise<AccountKeys> {
  const mk = await argon2id(utf8(passphrase.normalize("NFC")), salt, params);
  try {
    const authKey = await hkdfBytes(mk, LABELS.auth, KEY_LENGTH);
    const kek = await hkdfAesKey(mk, LABELS.kek, WRAPPING_KEY_USAGES);
    return { authKey, kek };
  } finally {
    mk.fill(0);
  }
}

export interface NewAccountKey {
  /** `UK` — non-extractable, for the key store. */
  accountKey: CryptoKey;
  /** `AES-GCM(KEK, UK)` — sent to the server (`wrappedAccountKey`). */
  wrappedAccountKey: Bytes;
}

/** A new random account key `UK`, wrapped under `KEK` (registration, SuperAdmin reset). */
export async function createAccountKey(kek: CryptoKey): Promise<NewAccountKey> {
  const raw = generateKeyBytes();
  try {
    const wrappedAccountKey = await wrapKeyBytes(kek, raw, WRAP_PURPOSE.accountKey);
    const accountKey = await importAesKey(raw, false, WRAPPING_KEY_USAGES);
    return { accountKey, wrappedAccountKey };
  } finally {
    raw.fill(0);
  }
}

/** Unwraps `UK` as a non-extractable key (sign-in). */
export async function openAccountKey(
  kek: CryptoKey,
  wrappedAccountKey: Uint8Array,
): Promise<CryptoKey> {
  return unwrapKey(kek, wrappedAccountKey, WRAP_PURPOSE.accountKey, {
    extractable: false,
    usages: WRAPPING_KEY_USAGES,
  });
}

/** Re-wraps `UK` under a new `KEK` (password or passphrase change); nothing else changes. */
export async function rewrapAccountKey(
  oldKek: CryptoKey,
  newKek: CryptoKey,
  wrappedAccountKey: Uint8Array,
): Promise<Bytes> {
  const transient = await unwrapKey(oldKek, wrappedAccountKey, WRAP_PURPOSE.accountKey, {
    extractable: true,
    usages: WRAPPING_KEY_USAGES,
  });
  return wrapCryptoKey(newKek, transient, WRAP_PURPOSE.accountKey);
}

// ── Vault keys ──────────────────────────────────────────────────────────────────

export interface NewVaultKey {
  /** `VK` — non-extractable, for content encryption. */
  vaultKey: CryptoKey;
  /** `AES-GCM(UK, VK)` — the owner copy stored by the server. */
  wrappedVaultKey: Bytes;
  /** The same `VK`, extractable: pass it to `createShareMaterial` once, then drop it. */
  extractableVaultKey: CryptoKey;
}

/** A new random vault key `VK`, wrapped under the account key `UK`. */
export async function createVaultKey(accountKey: CryptoKey): Promise<NewVaultKey> {
  const raw = generateKeyBytes();
  try {
    const wrappedVaultKey = await wrapKeyBytes(accountKey, raw, WRAP_PURPOSE.vaultKeyOwner);
    const vaultKey = await importAesKey(raw, false, DATA_KEY_USAGES);
    const extractableVaultKey = await importAesKey(raw, true, DATA_KEY_USAGES);
    return { vaultKey, wrappedVaultKey, extractableVaultKey };
  } finally {
    raw.fill(0);
  }
}

/** Unwraps the owner copy of `VK` as a non-extractable key. */
export async function openVaultKey(
  accountKey: CryptoKey,
  wrappedVaultKey: Uint8Array,
): Promise<CryptoKey> {
  return unwrapKey(accountKey, wrappedVaultKey, WRAP_PURPOSE.vaultKeyOwner, {
    extractable: false,
    usages: DATA_KEY_USAGES,
  });
}

/** Unwraps the owner copy of `VK` as extractable, only for a rotation to re-wrap it. */
export async function openVaultKeyForRotation(
  accountKey: CryptoKey,
  wrappedVaultKey: Uint8Array,
): Promise<CryptoKey> {
  return unwrapKey(accountKey, wrappedVaultKey, WRAP_PURPOSE.vaultKeyOwner, {
    extractable: true,
    usages: DATA_KEY_USAGES,
  });
}
