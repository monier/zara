// @vitest-environment node
import "fake-indexeddb/auto";
import { beforeEach, describe, expect, it } from "vitest";
import { hex } from "../../test/bytes";
import { decryptText, encryptText } from "./content";
import { ACCOUNT_KEY_ID, keyStore, vaultKeyId } from "./keyStore";
import { DATA_KEY_USAGES, generateKeyBytes, importAesKey } from "./primitives";

const ctx = { vaultId: "Ab3x9KqT", itemId: "item-1", rev: 1 };
const newKey = (extractable = false) =>
  importAesKey(generateKeyBytes(), extractable, DATA_KEY_USAGES);

beforeEach(async () => {
  await keyStore.clear();
});

describe("keyStore", () => {
  it("returns a stored key that still works but cannot be exported", async () => {
    const key = await newKey();
    await keyStore.put(ACCOUNT_KEY_ID, key);

    const read = await keyStore.get(ACCOUNT_KEY_ID);

    expect(read).toBeInstanceOf(CryptoKey);
    expect(read?.extractable).toBe(false);
    await expect(crypto.subtle.exportKey("raw", read as CryptoKey)).rejects.toThrow();
    await expect(crypto.subtle.exportKey("jwk", read as CryptoKey)).rejects.toThrow();
    const sealed = await encryptText(key, "kept", ctx);
    expect(await decryptText(read as CryptoKey, sealed, ctx)).toBe("kept");
  });

  it("refuses to store an extractable key", async () => {
    await expect(keyStore.put(ACCOUNT_KEY_ID, await newKey(true))).rejects.toThrow(TypeError);
    expect(await keyStore.get(ACCOUNT_KEY_ID)).toBeUndefined();
  });

  it("keeps vault keys apart by tag and deletes one without touching the others", async () => {
    const tagA = hex("00112233445566778899aabbccddeeff");
    const tagB = hex("ffeeddccbbaa99887766554433221100");
    await keyStore.put(vaultKeyId(tagA), await newKey());
    await keyStore.put(vaultKeyId(tagB), await newKey());

    await keyStore.delete(vaultKeyId(tagA));

    expect(vaultKeyId(tagA)).toBe("vault:ABEiM0RVZneImaq7zN3u_w");
    expect(await keyStore.get(vaultKeyId(tagA))).toBeUndefined();
    expect(await keyStore.get(vaultKeyId(tagB))).toBeInstanceOf(CryptoKey);
  });

  it("removes every key on clear", async () => {
    await keyStore.put(ACCOUNT_KEY_ID, await newKey());
    await keyStore.put(vaultKeyId(hex("01".repeat(16))), await newKey());

    await keyStore.clear();

    expect(await keyStore.get(ACCOUNT_KEY_ID)).toBeUndefined();
    expect(await keyStore.get(vaultKeyId(hex("01".repeat(16))))).toBeUndefined();
  });

  it("replaces a key put again under the same id", async () => {
    const first = await newKey();
    const second = await newKey();
    await keyStore.put(ACCOUNT_KEY_ID, first);
    await keyStore.put(ACCOUNT_KEY_ID, second);

    const sealed = await encryptText(second, "second", ctx);

    expect(await decryptText((await keyStore.get(ACCOUNT_KEY_ID)) as CryptoKey, sealed, ctx)).toBe(
      "second",
    );
  });
});
