// Content encryption under the vault key (plan section 3.3): text items, file manifests, and the
// owner-only copies of the vault name, vault ID and share password (plan section 3.2 step 4).

import {
  fromBase64Url,
  fromUtf8,
  lengthPrefixed,
  toBase64Url,
  uintBE,
  utf8,
  type Bytes,
} from "./encoding";
import { normalizeSharePassword, parseVaultId } from "./identifiers";
import {
  DATA_KEY_USAGES,
  KEY_LENGTH,
  generateKeyBytes,
  importAesKey,
  open,
  seal,
} from "./primitives";

/** Binds an item ciphertext to its place: the canonical vault ID, the item ID and its revision. */
export interface ItemContext {
  vaultId: string;
  itemId: string;
  rev: number;
}

/** `AAD = vaultId ‖ itemId ‖ rev` (length-prefixed; rev as 8-byte big-endian). */
export function itemAad({ vaultId, itemId, rev }: ItemContext): Bytes {
  const id = parseVaultId(vaultId);
  if (id === null) throw new RangeError("Invalid vault ID");
  if (itemId.length === 0) throw new RangeError("Item ID required");
  return lengthPrefixed(id, itemId, uintBE(rev, 8));
}

/** `AES-GCM(VK, text)` with a random nonce; the text is the item's Tiptap JSON, serialised. */
export async function encryptText(
  vaultKey: CryptoKey,
  text: string,
  context: ItemContext,
): Promise<Bytes> {
  return seal(vaultKey, utf8(text), itemAad(context));
}

/** Decrypts a text item; throws `DecryptionError` on tampering or a wrong vault, item or `rev`. */
export async function decryptText(
  vaultKey: CryptoKey,
  sealed: Uint8Array,
  context: ItemContext,
): Promise<string> {
  return fromUtf8(await open(vaultKey, sealed, itemAad(context)));
}

// ── File manifests ──────────────────────────────────────────────────────────────

export const DEFAULT_CHUNK_SIZE = 4 * 1024 * 1024;

/** A whole-file SHA-256: 32 bytes, 43 base64url characters without padding. */
const SHA256_LENGTH = 32;
const SHA256_B64URL = /^[A-Za-z0-9_-]{43}$/;

/** The decrypted manifest of a file item. `FK` is the file key, base64url. */
export interface FileManifest {
  name: string;
  type: string;
  size: number;
  chunkSize: number;
  chunkCount: number;
  FK: string;
  /**
   * The file's last-modified time (ms), optional: with name and size it lets the owner's browser
   * recognise an unfinished upload when the same file is dropped again (resume).
   */
  modified?: number;
  /**
   * SHA-256 of the whole plaintext file (base64url), optional for manifests sealed before it
   * existed. The resume proof: a file dropped again continues an unfinished upload only when its
   * own digest equals this one, so no chunk index is ever sealed twice under FK with different
   * plaintext (chunk nonces are the indices).
   */
  sha256?: string;
}

/** Number of chunks for a size; an empty file still has one (empty, last) chunk. */
export function chunkCountFor(size: number, chunkSize: number): number {
  return Math.max(1, Math.ceil(size / chunkSize));
}

export interface NewFileManifest {
  manifest: FileManifest;
  /** `FK` imported as a non-extractable key, for the chunk functions. */
  fileKey: CryptoKey;
}

/** A manifest with a fresh random file key `FK`. */
export async function createFileManifest(
  file: { name: string; type: string; size: number; lastModified?: number; sha256?: Uint8Array },
  chunkSize: number = DEFAULT_CHUNK_SIZE,
): Promise<NewFileManifest> {
  if (!Number.isSafeInteger(file.size) || file.size < 0) throw new RangeError("Invalid file size");
  if (!Number.isSafeInteger(chunkSize) || chunkSize < 1) throw new RangeError("Invalid chunk size");
  if (file.sha256 !== undefined && file.sha256.length !== SHA256_LENGTH) {
    throw new RangeError("Invalid file digest");
  }
  const raw = generateKeyBytes();
  try {
    const manifest: FileManifest = {
      name: file.name,
      type: file.type,
      size: file.size,
      chunkSize,
      chunkCount: chunkCountFor(file.size, chunkSize),
      FK: toBase64Url(raw),
      ...(file.lastModified === undefined ? {} : { modified: file.lastModified }),
      ...(file.sha256 === undefined ? {} : { sha256: toBase64Url(file.sha256) }),
    };
    return { manifest, fileKey: await importAesKey(raw, false, DATA_KEY_USAGES) };
  } finally {
    raw.fill(0);
  }
}

function isManifest(value: unknown): value is FileManifest {
  if (typeof value !== "object" || value === null) return false;
  const m = value as Record<string, unknown>;
  return (
    typeof m.name === "string" &&
    typeof m.type === "string" &&
    typeof m.FK === "string" &&
    Number.isSafeInteger(m.size) &&
    Number.isSafeInteger(m.chunkSize) &&
    Number.isSafeInteger(m.chunkCount) &&
    (m.size as number) >= 0 &&
    (m.modified === undefined || Number.isSafeInteger(m.modified)) &&
    (m.sha256 === undefined || (typeof m.sha256 === "string" && SHA256_B64URL.test(m.sha256))) &&
    (m.chunkSize as number) >= 1 &&
    m.chunkCount === chunkCountFor(m.size as number, m.chunkSize as number)
  );
}

/** Encrypts a manifest like a text item (same AAD). */
export async function encryptManifest(
  vaultKey: CryptoKey,
  manifest: FileManifest,
  context: ItemContext,
): Promise<Bytes> {
  if (!isManifest(manifest)) throw new TypeError("Invalid file manifest");
  return encryptText(vaultKey, JSON.stringify(manifest), context);
}

/** Decrypts and validates a manifest, and imports its `FK` as a non-extractable key. */
export async function decryptManifest(
  vaultKey: CryptoKey,
  sealed: Uint8Array,
  context: ItemContext,
): Promise<NewFileManifest> {
  const parsed: unknown = JSON.parse(await decryptText(vaultKey, sealed, context));
  if (!isManifest(parsed)) throw new TypeError("Invalid file manifest");
  const raw = fromBase64Url(parsed.FK);
  try {
    if (raw.length !== KEY_LENGTH) throw new TypeError("Invalid file manifest");
    return { manifest: parsed, fileKey: await importAesKey(raw, false, DATA_KEY_USAGES) };
  } finally {
    raw.fill(0);
  }
}

// ── Owner-only vault strings ────────────────────────────────────────────────────

/** AAD purpose labels of the vault strings (not named by the plan; see recommendations). */
export const VAULT_FIELD = Object.freeze({
  name: "zara/vault-name",
  vaultId: "zara/vault-id",
  password: "zara/share-password",
});

/** `AES-GCM(VK, name)` — `vaults.enc_name`. */
export async function encryptVaultName(vaultKey: CryptoKey, name: string): Promise<Bytes> {
  return seal(vaultKey, utf8(name), lengthPrefixed(VAULT_FIELD.name));
}

export async function decryptVaultName(vaultKey: CryptoKey, sealed: Uint8Array): Promise<string> {
  return fromUtf8(await open(vaultKey, sealed, lengthPrefixed(VAULT_FIELD.name)));
}

/** `AES-GCM(VK, vaultId)` — `vaults.enc_vault_id`, so the owner can show the link on any device. */
export async function encryptVaultIdCopy(vaultKey: CryptoKey, vaultId: string): Promise<Bytes> {
  const id = parseVaultId(vaultId);
  if (id === null) throw new RangeError("Invalid vault ID");
  return seal(vaultKey, utf8(id), lengthPrefixed(VAULT_FIELD.vaultId));
}

export async function decryptVaultIdCopy(vaultKey: CryptoKey, sealed: Uint8Array): Promise<string> {
  const id = parseVaultId(
    fromUtf8(await open(vaultKey, sealed, lengthPrefixed(VAULT_FIELD.vaultId))),
  );
  if (id === null) throw new TypeError("Invalid vault ID copy");
  return id;
}

/** `AES-GCM(VK, password)` — `vaults.enc_password`, so the owner can show the password again. */
export async function encryptPasswordCopy(vaultKey: CryptoKey, password: string): Promise<Bytes> {
  const pw = normalizeSharePassword(password);
  if (pw === null || pw !== password) throw new RangeError("Invalid share password");
  return seal(vaultKey, utf8(pw), lengthPrefixed(VAULT_FIELD.password));
}

export async function decryptPasswordCopy(
  vaultKey: CryptoKey,
  sealed: Uint8Array,
): Promise<string> {
  const text = fromUtf8(await open(vaultKey, sealed, lengthPrefixed(VAULT_FIELD.password)));
  const pw = normalizeSharePassword(text);
  if (pw === null || pw !== text) throw new TypeError("Invalid password copy");
  return pw;
}
