// File chunks (plan sections 3.3 and 3.4): each chunk is `AES-GCM(FK, chunk)` with
// nonce = chunk index (96-bit big-endian) and AAD = itemId ‖ index ‖ isLast, so reordering,
// truncation and cross-file substitution all fail authentication. A chunk ciphertext is
// `ciphertext ‖ tag` (the nonce is implied by the index and never stored).
//
// FK is unique per file, so an index-derived nonce is never reused under the same key — but a
// chunk must never be re-encrypted with different content under the same FK and index.

import type { FileManifest } from "./content";
import { concatBytes, lengthPrefixed, uintBE, type Bytes } from "./encoding";
import {
  DecryptionError,
  TAG_LENGTH,
  aesGcmDecryptWithNonce,
  aesGcmEncryptWithNonce,
} from "./primitives";

/** The 12-byte nonce of chunk `index`. */
export function chunkNonce(index: number): Bytes {
  return concatBytes(new Uint8Array(4), uintBE(index, 8));
}

/** `AAD = itemId ‖ index ‖ isLast` (length-prefixed; index 4-byte big-endian; isLast one byte 0/1). */
export function chunkAad(itemId: string, index: number, isLast: boolean): Bytes {
  if (itemId.length === 0) throw new RangeError("Item ID required");
  return lengthPrefixed(itemId, uintBE(index, 4), Uint8Array.of(isLast ? 1 : 0));
}

function assertIndex(manifest: FileManifest, index: number): void {
  if (!Number.isSafeInteger(index) || index < 0 || index >= manifest.chunkCount) {
    throw new RangeError("Chunk index out of range");
  }
}

/** Encrypts one plaintext chunk. */
export async function encryptChunk(
  fileKey: CryptoKey,
  itemId: string,
  index: number,
  isLast: boolean,
  plaintext: Uint8Array,
): Promise<Bytes> {
  return aesGcmEncryptWithNonce(
    fileKey,
    chunkNonce(index),
    plaintext,
    chunkAad(itemId, index, isLast),
  );
}

/** Decrypts one chunk; throws `DecryptionError` on tampering, a wrong index, item or `isLast`. */
export async function decryptChunk(
  fileKey: CryptoKey,
  itemId: string,
  index: number,
  isLast: boolean,
  ciphertext: Uint8Array,
): Promise<Bytes> {
  return aesGcmDecryptWithNonce(
    fileKey,
    chunkNonce(index),
    ciphertext,
    chunkAad(itemId, index, isLast),
  );
}

export interface EncryptedChunk {
  index: number;
  isLast: boolean;
  ciphertext: Bytes;
}

/** Reads and encrypts chunk `index` of `file` (random access, for resumed or parallel uploads). */
export async function encryptFileChunk(
  file: Blob,
  fileKey: CryptoKey,
  itemId: string,
  manifest: FileManifest,
  index: number,
): Promise<EncryptedChunk> {
  if (file.size !== manifest.size) throw new RangeError("File does not match its manifest");
  assertIndex(manifest, index);
  const start = index * manifest.chunkSize;
  const plaintext = new Uint8Array(
    await file.slice(start, start + manifest.chunkSize).arrayBuffer(),
  );
  const isLast = index === manifest.chunkCount - 1;
  return {
    index,
    isLast,
    ciphertext: await encryptChunk(fileKey, itemId, index, isLast, plaintext),
  };
}

/**
 * Encrypts `file` one chunk at a time, in order, reading only the chunk being encrypted — memory
 * stays flat whatever the file size. `skip` leaves out chunks already received (resume).
 */
export async function* encryptFileChunks(
  file: Blob,
  fileKey: CryptoKey,
  itemId: string,
  manifest: FileManifest,
  skip: (index: number) => boolean = () => false,
): AsyncGenerator<EncryptedChunk> {
  for (let index = 0; index < manifest.chunkCount; index++) {
    if (!skip(index)) yield await encryptFileChunk(file, fileKey, itemId, manifest, index);
  }
}

/**
 * Splits a Blob holding the concatenated chunk ciphertexts (e.g. a temporary file) into chunks,
 * reading one at a time.
 */
export async function* ciphertextChunksFromBlob(
  ciphertext: Blob,
  manifest: FileManifest,
): AsyncGenerator<Bytes> {
  const stride = manifest.chunkSize + TAG_LENGTH;
  for (let start = 0; start < ciphertext.size; start += stride) {
    yield new Uint8Array(await ciphertext.slice(start, start + stride).arrayBuffer());
  }
}

/**
 * Decrypts chunk ciphertexts given in order and yields the plaintext chunks. Fails with
 * `DecryptionError` as soon as a chunk does not authenticate, when chunks are missing (a dropped
 * last chunk), when there are too many, or when the total size differs from the manifest. The
 * caller must discard any partial output on failure.
 */
export async function* decryptFileChunks(
  chunks: AsyncIterable<Uint8Array> | Iterable<Uint8Array>,
  fileKey: CryptoKey,
  itemId: string,
  manifest: FileManifest,
): AsyncGenerator<Bytes> {
  let index = 0;
  let total = 0;
  for await (const ciphertext of chunks) {
    if (index >= manifest.chunkCount) throw new DecryptionError();
    const isLast = index === manifest.chunkCount - 1;
    const plaintext = await decryptChunk(fileKey, itemId, index, isLast, ciphertext);
    if (!isLast && plaintext.length !== manifest.chunkSize) throw new DecryptionError();
    total += plaintext.length;
    index++;
    yield plaintext;
  }
  if (index !== manifest.chunkCount || total !== manifest.size) throw new DecryptionError();
}
