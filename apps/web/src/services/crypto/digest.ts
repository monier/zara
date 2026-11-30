// A streaming SHA-256 over a whole file, for the upload-resume proof (plan section 3.4): WebCrypto's
// digest is one-shot and would hold the whole file in memory, so the file is read in slices and fed
// to hash-wasm's incremental SHA-256 (the module already used for Argon2id, loaded on demand).
// Memory stays at one slice whatever the file size; the cost is one extra read pass over the file.

import { DEFAULT_CHUNK_SIZE } from "./content";
import type { Bytes } from "./encoding";

/** SHA-256 of `blob`, read `sliceSize` bytes at a time. */
export async function sha256OfBlob(
  blob: Blob,
  sliceSize: number = DEFAULT_CHUNK_SIZE,
): Promise<Bytes> {
  if (!Number.isSafeInteger(sliceSize) || sliceSize < 1) throw new RangeError("Invalid slice size");
  const { createSHA256 } = await import("hash-wasm");
  const hasher = await createSHA256();
  hasher.init();
  for (let offset = 0; offset < blob.size; offset += sliceSize) {
    hasher.update(new Uint8Array(await blob.slice(offset, offset + sliceSize).arrayBuffer()));
  }
  return new Uint8Array(hasher.digest("binary"));
}
