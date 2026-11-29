// @vitest-environment node
import { describe, expect, it } from "vitest";
import { flipBit, hex, toHex } from "../../test/bytes";
import {
  chunkNonce,
  ciphertextChunksFromBlob,
  decryptChunk,
  decryptFileChunks,
  encryptChunk,
  encryptFileChunks,
} from "./chunks";
import { createFileManifest, type FileManifest } from "./content";
import { concatBytes, fromUtf8, utf8, type Bytes } from "./encoding";
import { DATA_KEY_USAGES, DecryptionError, importAesKey } from "./primitives";
import { VECTORS } from "./vectors";

const V = VECTORS;
const CHUNK = 1024;

function sampleBytes(size: number): Bytes {
  return Uint8Array.from({ length: size }, (_, i) => (i * 31 + 7) & 255);
}

async function encryptSample(size: number, itemId = "item-1") {
  const plaintext = sampleBytes(size);
  const { manifest, fileKey } = await createFileManifest({ name: "f.bin", type: "", size }, CHUNK);
  const chunks: Bytes[] = [];
  for await (const c of encryptFileChunks(new Blob([plaintext]), fileKey, itemId, manifest)) {
    chunks.push(c.ciphertext);
  }
  return { plaintext, manifest, fileKey, chunks };
}

async function decryptAll(
  chunks: Iterable<Uint8Array> | AsyncIterable<Uint8Array>,
  fileKey: CryptoKey,
  manifest: FileManifest,
  itemId = "item-1",
): Promise<Bytes> {
  const out: Bytes[] = [];
  for await (const p of decryptFileChunks(chunks, fileKey, itemId, manifest)) out.push(p);
  return concatBytes(...out);
}

describe("chunk encryption", () => {
  it("decrypts the fixed chunk vector (nonce = index, AAD = itemId ‖ index ‖ isLast)", async () => {
    const key = await importAesKey(hex(V.chunk.fileKey), false, DATA_KEY_USAGES);
    const plaintext = await decryptChunk(
      key,
      V.chunk.itemId,
      V.chunk.index,
      V.chunk.isLast,
      hex(V.chunk.ciphertext),
    );

    expect(fromUtf8(plaintext)).toBe(V.chunk.plaintext);
  });

  it("uses the chunk index as a 96-bit big-endian nonce", () => {
    expect(toHex(chunkNonce(258))).toBe("000000000000000000000102");
  });

  it("fails when a chunk is decrypted with the wrong isLast flag, index or item", async () => {
    const key = await importAesKey(hex(V.chunk.fileKey), false, DATA_KEY_USAGES);
    const ct = await encryptChunk(key, "item-2", 1, true, utf8("x"));

    await expect(decryptChunk(key, "item-2", 1, false, ct)).rejects.toThrow(DecryptionError);
    await expect(decryptChunk(key, "item-2", 2, true, ct)).rejects.toThrow(DecryptionError);
    await expect(decryptChunk(key, "item-3", 1, true, ct)).rejects.toThrow(DecryptionError);
  });
});

describe("file chunk iterators over a Blob", () => {
  it("round-trips a multi-chunk file with a partial last chunk", async () => {
    const { plaintext, manifest, fileKey, chunks } = await encryptSample(CHUNK * 3 + 100);

    expect(chunks).toHaveLength(4);
    expect(await decryptAll(chunks, fileKey, manifest)).toEqual(plaintext);
  });

  it("round-trips an exact multiple of the chunk size and an empty file", async () => {
    const exact = await encryptSample(CHUNK * 2);
    const empty = await encryptSample(0);

    expect(exact.chunks).toHaveLength(2);
    expect(await decryptAll(exact.chunks, exact.fileKey, exact.manifest)).toEqual(exact.plaintext);
    expect(empty.chunks).toHaveLength(1);
    expect(await decryptAll(empty.chunks, empty.fileKey, empty.manifest)).toHaveLength(0);
  });

  it("reads concatenated chunk ciphertexts back from a Blob", async () => {
    const { plaintext, manifest, fileKey, chunks } = await encryptSample(CHUNK * 2 + 5);
    const stored = new Blob(chunks);

    expect(await decryptAll(ciphertextChunksFromBlob(stored, manifest), fileKey, manifest)).toEqual(
      plaintext,
    );
  });

  it("skips chunks already received, for a resumed upload", async () => {
    const plaintext = sampleBytes(CHUNK * 3);
    const { manifest, fileKey } = await createFileManifest(
      { name: "f", type: "", size: plaintext.length },
      CHUNK,
    );
    const indices: number[] = [];
    for await (const c of encryptFileChunks(
      new Blob([plaintext]),
      fileKey,
      "item-1",
      manifest,
      (i) => i !== 1,
    )) {
      indices.push(c.index);
    }

    expect(indices).toEqual([1]);
  });

  it("fails for a tampered byte", async () => {
    const { manifest, fileKey, chunks } = await encryptSample(CHUNK * 2 + 1);
    chunks[1] = flipBit(chunks[1], 3);

    await expect(decryptAll(chunks, fileKey, manifest)).rejects.toThrow(DecryptionError);
  });

  it("fails for two swapped chunks", async () => {
    const { manifest, fileKey, chunks } = await encryptSample(CHUNK * 3);
    [chunks[0], chunks[1]] = [chunks[1], chunks[0]];

    await expect(decryptAll(chunks, fileKey, manifest)).rejects.toThrow(DecryptionError);
  });

  it("fails when the last chunk is dropped", async () => {
    const { manifest, fileKey, chunks } = await encryptSample(CHUNK * 3);

    await expect(decryptAll(chunks.slice(0, 2), fileKey, manifest)).rejects.toThrow(
      DecryptionError,
    );
  });

  it("fails when the stream is truncated to a manifest that claims fewer chunks", async () => {
    const { fileKey, chunks, manifest } = await encryptSample(CHUNK * 3);
    const shorter = { ...manifest, size: CHUNK * 2, chunkCount: 2 };

    await expect(decryptAll(chunks.slice(0, 2), fileKey, shorter)).rejects.toThrow(DecryptionError);
  });

  it("fails when an extra chunk is appended", async () => {
    const { manifest, fileKey, chunks } = await encryptSample(CHUNK * 2);

    await expect(decryptAll([...chunks, chunks[1]], fileKey, manifest)).rejects.toThrow(
      DecryptionError,
    );
  });

  it("fails when a chunk of another file under the same key is substituted", async () => {
    const a = await encryptSample(CHUNK * 2, "item-a");
    const plaintext = sampleBytes(CHUNK * 2);
    const other: Bytes[] = [];
    for await (const c of encryptFileChunks(
      new Blob([plaintext]),
      a.fileKey,
      "item-b",
      a.manifest,
    )) {
      other.push(c.ciphertext);
    }

    await expect(
      decryptAll([a.chunks[0], other[1]], a.fileKey, a.manifest, "item-a"),
    ).rejects.toThrow(DecryptionError);
  });

  it("refuses a Blob whose size does not match the manifest", async () => {
    const { manifest, fileKey } = await createFileManifest(
      { name: "f", type: "", size: 10 },
      CHUNK,
    );
    const iterator = encryptFileChunks(new Blob([sampleBytes(11)]), fileKey, "item-1", manifest);

    await expect(iterator.next()).rejects.toThrow(RangeError);
  });
});
