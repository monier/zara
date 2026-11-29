// The short link and the share copy of the vault key (plan section 3.2).

import { argon2id, type KdfParams } from "./argon2";
import { lengthPrefixed, utf8, type Bytes } from "./encoding";
import { parseVaultId, normalizeSharePassword } from "./identifiers";
import { LABELS, SALT_LENGTH, WRAP_PURPOSE, generateSalt, unwrapKey, wrapCryptoKey } from "./keys";
import {
  DATA_KEY_USAGES,
  WRAPPING_KEY_USAGES,
  hkdfAesKey,
  hkdfBytes,
  hkdfHmacKey,
  hkdfSubKey,
  hmacSha256,
} from "./primitives";

export const TAG_LENGTH_BYTES = 16;

export interface LinkKeys {
  /** `HKDF(root, "zara/tag")`, 16 bytes — the only value the server receives; it finds the vault by it. */
  tag: Bytes;
  /** `LS = HKDF(root, "zara/link")` — never sent; a non-extractable HKDF key. */
  linkSecret: CryptoKey;
}

/** `root = Argon2id(vaultId, instanceSalt)`, then `tag` and `LS`. `root` is wiped before returning. */
export async function deriveLink(
  vaultId: string,
  instanceSalt: Uint8Array,
  params: KdfParams,
): Promise<LinkKeys> {
  const id = parseVaultId(vaultId);
  if (id === null) throw new RangeError("Invalid vault ID");
  const root = await argon2id(utf8(id), instanceSalt, params);
  try {
    const tag = await hkdfBytes(root, LABELS.tag, TAG_LENGTH_BYTES);
    const linkSecret = await hkdfSubKey(root, LABELS.link);
    return { tag, linkSecret };
  } finally {
    root.fill(0);
  }
}

function canonicalPassword(password: string): string {
  const pw = normalizeSharePassword(password);
  if (pw === null || pw !== password) throw new RangeError("Invalid share password");
  return pw;
}

/** `verifier = HMAC(HKDF(LS, "zara/share-auth"), shareSalt ‖ password)` — sent to `unlock`. */
export async function computeVerifier(
  linkSecret: CryptoKey,
  password: string,
  shareSalt: Uint8Array,
): Promise<Bytes> {
  const pw = canonicalPassword(password);
  if (shareSalt.length !== SALT_LENGTH) throw new RangeError("Share salts are 16 bytes");
  const authKey = await hkdfHmacKey(linkSecret, LABELS.shareAuth);
  return hmacSha256(authKey, lengthPrefixed(shareSalt, pw));
}

/** `wrapKey = HKDF(LS, salt = shareSalt, info = "zara/share-wrap" ‖ password)`. */
function deriveShareWrapKey(
  linkSecret: CryptoKey,
  password: string,
  shareSalt: Uint8Array,
): Promise<CryptoKey> {
  return hkdfAesKey(
    linkSecret,
    lengthPrefixed(LABELS.shareWrap, password),
    WRAPPING_KEY_USAGES,
    shareSalt,
  );
}

export interface ShareMaterial {
  /** Random per password generation ("epoch"), public. */
  shareSalt: Bytes;
  /** 32 bytes; the server stores `SHA-256(verifier)` only. */
  verifier: Bytes;
  /** `AES-GCM(wrapKey, VK)`, released by the server only after a correct verifier. */
  wrappedVK: Bytes;
}

/**
 * Share material for one password generation. `vaultKey` must be extractable: the one returned
 * by `createVaultKey` at creation, or by `openVaultKeyForRotation` for a rotation.
 */
export async function createShareMaterial(
  linkSecret: CryptoKey,
  password: string,
  vaultKey: CryptoKey,
): Promise<ShareMaterial> {
  const pw = canonicalPassword(password);
  const shareSalt = generateSalt();
  const verifier = await computeVerifier(linkSecret, pw, shareSalt);
  const wrapKey = await deriveShareWrapKey(linkSecret, pw, shareSalt);
  const wrappedVK = await wrapCryptoKey(wrapKey, vaultKey, WRAP_PURPOSE.vaultKeyShare);
  return { shareSalt, verifier, wrappedVK };
}

/** The viewer side: unwraps `VK` as a non-extractable key; throws `DecryptionError` for a wrong password. */
export async function openShare(
  linkSecret: CryptoKey,
  password: string,
  shareSalt: Uint8Array,
  wrappedVK: Uint8Array,
): Promise<CryptoKey> {
  const pw = canonicalPassword(password);
  if (shareSalt.length !== SALT_LENGTH) throw new RangeError("Share salts are 16 bytes");
  const wrapKey = await deriveShareWrapKey(linkSecret, pw, shareSalt);
  return unwrapKey(wrapKey, wrappedVK, WRAP_PURPOSE.vaultKeyShare, {
    extractable: false,
    usages: DATA_KEY_USAGES,
  });
}
