// Thin wrappers over WebCrypto: HKDF-SHA-256, HMAC-SHA-256, SHA-256 and AES-256-GCM with the
// sealed layout `nonce (12 bytes) ‖ ciphertext ‖ tag (16 bytes)`.

import { concatBytes, utf8, type Bytes } from "./encoding";
import { randomBytes } from "./random";

export const KEY_LENGTH = 32;
export const NONCE_LENGTH = 12;
export const TAG_LENGTH = 16;

const subtle = (): SubtleCrypto => globalThis.crypto.subtle;

/** Usages of an AES key that protects data. */
export const DATA_KEY_USAGES: KeyUsage[] = ["encrypt", "decrypt"];
/** Usages of an AES key that protects other keys (KEK, account key, share wrap key). */
export const WRAPPING_KEY_USAGES: KeyUsage[] = ["encrypt", "wrapKey", "unwrapKey"];

/** The bytes of an HKDF `info` (or label): a string is UTF-8 encoded. */
export type Info = Uint8Array | string;

function infoBytes(info: Info): Bytes {
  return typeof info === "string" ? utf8(info) : new Uint8Array(info);
}

async function hkdfBase(ikm: Uint8Array | CryptoKey): Promise<CryptoKey> {
  if (ikm instanceof CryptoKey) return ikm;
  return subtle().importKey("raw", new Uint8Array(ikm), "HKDF", false, ["deriveBits", "deriveKey"]);
}

/**
 * HKDF-SHA-256 (RFC 5869) output bytes. `salt` defaults to empty, which RFC 5869 treats as
 * 32 zero bytes. `ikm` may be raw bytes or a non-extractable HKDF `CryptoKey`.
 */
export async function hkdfBytes(
  ikm: Uint8Array | CryptoKey,
  info: Info,
  length: number,
  salt: Uint8Array = new Uint8Array(0),
): Promise<Bytes> {
  const bits = await subtle().deriveBits(
    { name: "HKDF", hash: "SHA-256", salt: new Uint8Array(salt), info: infoBytes(info) },
    await hkdfBase(ikm),
    length * 8,
  );
  return new Uint8Array(bits);
}

/** HKDF-SHA-256 into a non-extractable AES-256-GCM key. */
export async function hkdfAesKey(
  ikm: Uint8Array | CryptoKey,
  info: Info,
  usages: KeyUsage[],
  salt: Uint8Array = new Uint8Array(0),
): Promise<CryptoKey> {
  return subtle().deriveKey(
    { name: "HKDF", hash: "SHA-256", salt: new Uint8Array(salt), info: infoBytes(info) },
    await hkdfBase(ikm),
    { name: "AES-GCM", length: 256 },
    false,
    usages,
  );
}

/** HKDF-SHA-256 into a non-extractable HKDF key, to derive further keys from. */
export async function hkdfSubKey(ikm: Uint8Array | CryptoKey, info: Info): Promise<CryptoKey> {
  const bytes = await hkdfBytes(ikm, info, KEY_LENGTH);
  return subtle().importKey("raw", bytes, "HKDF", false, ["deriveBits", "deriveKey"]);
}

/** HKDF-SHA-256 into a non-extractable HMAC-SHA-256 signing key (32 bytes). */
export async function hkdfHmacKey(ikm: Uint8Array | CryptoKey, info: Info): Promise<CryptoKey> {
  return subtle().deriveKey(
    { name: "HKDF", hash: "SHA-256", salt: new Uint8Array(0), info: infoBytes(info) },
    await hkdfBase(ikm),
    { name: "HMAC", hash: "SHA-256", length: 256 },
    false,
    ["sign"],
  );
}

/** HMAC-SHA-256. */
export async function hmacSha256(key: CryptoKey, data: Uint8Array): Promise<Bytes> {
  return new Uint8Array(await subtle().sign("HMAC", key, new Uint8Array(data)));
}

/** SHA-256. */
export async function sha256(data: Uint8Array): Promise<Bytes> {
  return new Uint8Array(await subtle().digest("SHA-256", new Uint8Array(data)));
}

/** Imports 32 raw bytes as an AES-256-GCM key. */
export async function importAesKey(
  raw: Uint8Array,
  extractable: boolean,
  usages: KeyUsage[],
): Promise<CryptoKey> {
  if (raw.length !== KEY_LENGTH) throw new RangeError("AES-256 keys are 32 bytes");
  return subtle().importKey("raw", new Uint8Array(raw), { name: "AES-GCM" }, extractable, usages);
}

/** A fresh random 32-byte key. */
export function generateKeyBytes(): Bytes {
  return randomBytes(KEY_LENGTH);
}

/** AES-256-GCM with an explicit nonce; returns `ciphertext ‖ tag` only. */
export async function aesGcmEncryptWithNonce(
  key: CryptoKey,
  nonce: Uint8Array,
  plaintext: Uint8Array,
  aad: Uint8Array,
): Promise<Bytes> {
  if (nonce.length !== NONCE_LENGTH) throw new RangeError("AES-GCM nonces are 12 bytes");
  const ct = await subtle().encrypt(
    {
      name: "AES-GCM",
      iv: new Uint8Array(nonce),
      additionalData: new Uint8Array(aad),
      tagLength: 128,
    },
    key,
    new Uint8Array(plaintext),
  );
  return new Uint8Array(ct);
}

/** AES-256-GCM decryption with an explicit nonce of `ciphertext ‖ tag`; throws on any tampering. */
export async function aesGcmDecryptWithNonce(
  key: CryptoKey,
  nonce: Uint8Array,
  ciphertext: Uint8Array,
  aad: Uint8Array,
): Promise<Bytes> {
  if (nonce.length !== NONCE_LENGTH || ciphertext.length < TAG_LENGTH) throw new DecryptionError();
  try {
    const pt = await subtle().decrypt(
      {
        name: "AES-GCM",
        iv: new Uint8Array(nonce),
        additionalData: new Uint8Array(aad),
        tagLength: 128,
      },
      key,
      new Uint8Array(ciphertext),
    );
    return new Uint8Array(pt);
  } catch {
    throw new DecryptionError();
  }
}

/** AES-256-GCM with a random 96-bit nonce; returns `nonce ‖ ciphertext ‖ tag`. */
export async function seal(key: CryptoKey, plaintext: Uint8Array, aad: Uint8Array): Promise<Bytes> {
  const nonce = randomBytes(NONCE_LENGTH);
  return concatBytes(nonce, await aesGcmEncryptWithNonce(key, nonce, plaintext, aad));
}

/** Opens `nonce ‖ ciphertext ‖ tag`; throws `DecryptionError` on any tampering or wrong key. */
export async function open(key: CryptoKey, sealed: Uint8Array, aad: Uint8Array): Promise<Bytes> {
  if (sealed.length < NONCE_LENGTH + TAG_LENGTH) throw new DecryptionError();
  return aesGcmDecryptWithNonce(
    key,
    sealed.subarray(0, NONCE_LENGTH),
    sealed.subarray(NONCE_LENGTH),
    aad,
  );
}

/** Raised for every authentication failure, with no detail about which check failed. */
export class DecryptionError extends Error {
  constructor() {
    super("Decryption failed");
    this.name = "DecryptionError";
  }
}
