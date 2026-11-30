// @vitest-environment node
import { describe, expect, it } from "vitest";
import { flipBit, hex } from "../../test/bytes";
import {
  createFileManifest,
  decryptManifest,
  decryptPasswordCopy,
  decryptText,
  decryptVaultIdCopy,
  decryptVaultName,
  encryptManifest,
  encryptPasswordCopy,
  encryptText,
  encryptVaultIdCopy,
  encryptVaultName,
  itemAad,
} from "./content";
import { decryptChunk, encryptChunk } from "./chunks";
import { utf8 } from "./encoding";
import { DATA_KEY_USAGES, DecryptionError, generateKeyBytes, importAesKey } from "./primitives";
import { VECTORS } from "./vectors";

const V = VECTORS;
const newKey = () => importAesKey(generateKeyBytes(), false, DATA_KEY_USAGES);
const ctx = { vaultId: "Ab3x9KqT", itemId: "item-1", rev: 3 };

describe("text items", () => {
  it("decrypts the fixed text vector (AAD = vaultId ‖ itemId ‖ rev)", async () => {
    const key = await importAesKey(hex(V.vaultKey.vaultKey), false, DATA_KEY_USAGES);

    expect(await decryptText(key, hex(V.text.sealed), V.text)).toBe(V.text.plaintext);
  });

  it("round-trips Unicode text", async () => {
    const key = await newKey();
    const sealed = await encryptText(key, '{"text":"héllo €"}', ctx);

    expect(await decryptText(key, sealed, ctx)).toBe('{"text":"héllo €"}');
  });

  it("fails for a wrong rev, item, vault or key", async () => {
    const key = await newKey();
    const sealed = await encryptText(key, "x", ctx);

    await expect(decryptText(key, sealed, { ...ctx, rev: 4 })).rejects.toThrow(DecryptionError);
    await expect(decryptText(key, sealed, { ...ctx, itemId: "item-2" })).rejects.toThrow(
      DecryptionError,
    );
    await expect(decryptText(key, sealed, { ...ctx, vaultId: "Ab3x9KqU" })).rejects.toThrow(
      DecryptionError,
    );
    await expect(decryptText(await newKey(), sealed, ctx)).rejects.toThrow(DecryptionError);
  });

  it("fails after a tampered byte", async () => {
    const key = await newKey();
    const sealed = await encryptText(key, "hello", ctx);

    await expect(decryptText(key, flipBit(sealed, sealed.length - 1), ctx)).rejects.toThrow(
      DecryptionError,
    );
    await expect(decryptText(key, flipBit(sealed, 14), ctx)).rejects.toThrow(DecryptionError);
  });

  it("uses the exact vault ID in the AAD: other hyphens are another vault", () => {
    expect(itemAad({ ...ctx, vaultId: "Ab3x-9KqT" })).not.toEqual(
      itemAad({ ...ctx, vaultId: "Ab3x9KqT" }),
    );
  });
});

describe("file manifests", () => {
  it("round-trips the manifest and returns a non-extractable file key that decrypts the file's chunks", async () => {
    const vaultKey = await newKey();
    const { manifest, fileKey } = await createFileManifest(
      { name: "report.pdf", type: "application/pdf", size: 10 * 1024 * 1024 },
      4 * 1024 * 1024,
    );
    const sealed = await encryptManifest(vaultKey, manifest, ctx);
    const opened = await decryptManifest(vaultKey, sealed, ctx);

    expect(manifest.chunkCount).toBe(3);
    expect(opened.manifest).toEqual(manifest);
    expect(opened.fileKey.extractable).toBe(false);
    const ct = await encryptChunk(fileKey, ctx.itemId, 0, false, utf8("abc"));
    expect(await decryptChunk(opened.fileKey, ctx.itemId, 0, false, ct)).toEqual(utf8("abc"));
  });

  it("counts one chunk for an empty file", async () => {
    const { manifest } = await createFileManifest({ name: "empty", type: "", size: 0 });

    expect(manifest.chunkCount).toBe(1);
    expect(manifest.chunkSize).toBe(4 * 1024 * 1024);
  });

  it("fails for a wrong rev or a tampered byte", async () => {
    const vaultKey = await newKey();
    const { manifest } = await createFileManifest({ name: "a", type: "", size: 1 });
    const sealed = await encryptManifest(vaultKey, manifest, ctx);

    await expect(decryptManifest(vaultKey, sealed, { ...ctx, rev: 2 })).rejects.toThrow(
      DecryptionError,
    );
    await expect(decryptManifest(vaultKey, flipBit(sealed, 20), ctx)).rejects.toThrow(
      DecryptionError,
    );
  });

  it("rejects a manifest whose chunk count does not match its size", async () => {
    const vaultKey = await newKey();
    const { manifest } = await createFileManifest({ name: "a", type: "", size: 1 });
    const forged = await encryptText(vaultKey, JSON.stringify({ ...manifest, chunkCount: 2 }), ctx);

    await expect(encryptManifest(vaultKey, { ...manifest, chunkCount: 2 }, ctx)).rejects.toThrow(
      TypeError,
    );
    await expect(decryptManifest(vaultKey, forged, ctx)).rejects.toThrow(TypeError);
  });
});

describe("vault strings", () => {
  it("decrypts the fixed vault-name vector", async () => {
    const key = await importAesKey(hex(V.vaultKey.vaultKey), false, DATA_KEY_USAGES);

    expect(await decryptVaultName(key, hex(V.vaultName.sealed))).toBe(V.vaultName.plaintext);
  });

  it("round-trips the name, the vault ID copy and the password copy", async () => {
    const key = await newKey();

    expect(await decryptVaultName(key, await encryptVaultName(key, "Holiday plans"))).toBe(
      "Holiday plans",
    );
    expect(await decryptVaultIdCopy(key, await encryptVaultIdCopy(key, "Ab-3x9K-qT"))).toBe(
      "Ab-3x9K-qT",
    );
    expect(await decryptPasswordCopy(key, await encryptPasswordCopy(key, "7QK2ZD"))).toBe("7QK2ZD");
  });

  it("does not let one field's ciphertext pass for another", async () => {
    const key = await newKey();
    const password = await encryptPasswordCopy(key, "7QK2ZD");

    await expect(decryptVaultName(key, password)).rejects.toThrow(DecryptionError);
    await expect(decryptVaultIdCopy(key, password)).rejects.toThrow(DecryptionError);
  });
});
