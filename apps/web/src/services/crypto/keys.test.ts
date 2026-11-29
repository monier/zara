// @vitest-environment node
import { describe, expect, it } from "vitest";
import { flipBit, hex, toHex } from "../../test/bytes";
import { DEFAULT_KDF_PARAMS } from "./argon2";
import { decryptText, encryptText } from "./content";
import {
  WRAPPED_KEY_LENGTH,
  WRAP_PURPOSE,
  createAccountKey,
  createVaultKey,
  deriveAccountKeys,
  generateSalt,
  openAccountKey,
  openVaultKey,
  openVaultKeyForRotation,
  rewrapAccountKey,
  unwrapKey,
} from "./keys";
import { DATA_KEY_USAGES, DecryptionError, WRAPPING_KEY_USAGES } from "./primitives";
import { VECTORS } from "./vectors";

const V = VECTORS;
const ctx = { vaultId: "Ab3x9KqT", itemId: "item-9", rev: 1 };

describe("deriveAccountKeys", () => {
  it("derives the fixed auth key vector from passphrase and salt", async () => {
    const { authKey } = await deriveAccountKeys(
      V.account.passphrase,
      hex(V.account.kdfSalt),
      V.kdfParams,
    );

    expect(toHex(authKey)).toBe(V.account.authKey);
  });

  it("derives the KEK that opens the fixed wrapped account key, which opens the fixed owner copy of the vault key", async () => {
    const { kek } = await deriveAccountKeys(
      V.account.passphrase,
      hex(V.account.kdfSalt),
      V.kdfParams,
    );
    const accountKey = await openAccountKey(kek, hex(V.account.wrappedAccountKey));
    const vaultKey = await openVaultKey(accountKey, hex(V.vaultKey.wrappedVaultKeyOwner));

    expect(await decryptText(vaultKey, hex(V.text.sealed), V.text)).toBe(V.text.plaintext);
  });

  it("returns a non-extractable KEK", async () => {
    const { kek } = await deriveAccountKeys("pass", generateSalt(), DEFAULT_KDF_PARAMS);

    expect(kek.extractable).toBe(false);
    await expect(crypto.subtle.exportKey("raw", kek)).rejects.toThrow();
  });

  it("normalises the passphrase to NFC, so composed and decomposed accents give the same keys", async () => {
    const salt = generateSalt();
    const composed = await deriveAccountKeys("café", salt, DEFAULT_KDF_PARAMS);
    const decomposed = await deriveAccountKeys("café", salt, DEFAULT_KDF_PARAMS);

    expect(toHex(composed.authKey)).toBe(toHex(decomposed.authKey));
  });

  it("refuses parameters weaker than the plan's", async () => {
    await expect(
      deriveAccountKeys("pass", generateSalt(), { ...DEFAULT_KDF_PARAMS, iterations: 1 }),
    ).rejects.toThrow(RangeError);
  });
});

describe("account key", () => {
  it("is created non-extractable, wrapped in 60 bytes, and opens again under the same KEK", async () => {
    const { kek } = await deriveAccountKeys("pass", generateSalt(), DEFAULT_KDF_PARAMS);
    const { accountKey, wrappedAccountKey } = await createAccountKey(kek);
    const reopened = await openAccountKey(kek, wrappedAccountKey);

    expect(accountKey.extractable).toBe(false);
    expect(reopened.extractable).toBe(false);
    expect(wrappedAccountKey).toHaveLength(WRAPPED_KEY_LENGTH);
    const { wrappedVaultKey } = await createVaultKey(accountKey);
    await expect(openVaultKey(reopened, wrappedVaultKey)).resolves.toBeInstanceOf(CryptoKey);
  });

  it("does not open under the KEK of a wrong password", async () => {
    const salt = generateSalt();
    const right = await deriveAccountKeys("right", salt, DEFAULT_KDF_PARAMS);
    const wrong = await deriveAccountKeys("wrong", salt, DEFAULT_KDF_PARAMS);
    const { wrappedAccountKey } = await createAccountKey(right.kek);

    await expect(openAccountKey(wrong.kek, wrappedAccountKey)).rejects.toThrow(DecryptionError);
  });

  it("does not open after a tampered byte", async () => {
    const { kek } = await deriveAccountKeys("pass", generateSalt(), DEFAULT_KDF_PARAMS);
    const { wrappedAccountKey } = await createAccountKey(kek);

    await expect(openAccountKey(kek, flipBit(wrappedAccountKey, 30))).rejects.toThrow(
      DecryptionError,
    );
  });

  it("is re-wrapped under a new KEK on a password change and is still the same key", async () => {
    const salt = generateSalt();
    const before = await deriveAccountKeys("old", salt, DEFAULT_KDF_PARAMS);
    const after = await deriveAccountKeys("new", salt, DEFAULT_KDF_PARAMS);
    const { accountKey, wrappedAccountKey } = await createAccountKey(before.kek);
    const { wrappedVaultKey } = await createVaultKey(accountKey);

    const rewrapped = await rewrapAccountKey(before.kek, after.kek, wrappedAccountKey);
    const reopened = await openAccountKey(after.kek, rewrapped);

    await expect(openVaultKey(reopened, wrappedVaultKey)).resolves.toBeInstanceOf(CryptoKey);
    await expect(openAccountKey(before.kek, rewrapped)).rejects.toThrow(DecryptionError);
  });
});

describe("vault key", () => {
  it("is non-extractable for content, with an extractable twin only for share material", async () => {
    const { kek } = await deriveAccountKeys("pass", generateSalt(), DEFAULT_KDF_PARAMS);
    const { accountKey } = await createAccountKey(kek);
    const { vaultKey, extractableVaultKey, wrappedVaultKey } = await createVaultKey(accountKey);

    expect(vaultKey.extractable).toBe(false);
    expect(extractableVaultKey.extractable).toBe(true);
    const sealed = await encryptText(vaultKey, "x", ctx);
    expect(await decryptText(extractableVaultKey, sealed, ctx)).toBe("x");

    const opened = await openVaultKey(accountKey, wrappedVaultKey);
    expect(opened.extractable).toBe(false);
    expect(await decryptText(opened, sealed, ctx)).toBe("x");
    expect((await openVaultKeyForRotation(accountKey, wrappedVaultKey)).extractable).toBe(true);
  });

  it("refuses a wrapped key replayed into another slot (purpose AAD)", async () => {
    const { kek } = await deriveAccountKeys("pass", generateSalt(), DEFAULT_KDF_PARAMS);
    const { accountKey, wrappedAccountKey } = await createAccountKey(kek);
    const { wrappedVaultKey } = await createVaultKey(accountKey);

    await expect(
      unwrapKey(kek, wrappedAccountKey, WRAP_PURPOSE.vaultKeyOwner, {
        extractable: false,
        usages: WRAPPING_KEY_USAGES,
      }),
    ).rejects.toThrow(DecryptionError);
    await expect(
      unwrapKey(accountKey, wrappedVaultKey, WRAP_PURPOSE.vaultKeyShare, {
        extractable: false,
        usages: DATA_KEY_USAGES,
      }),
    ).rejects.toThrow(DecryptionError);
  });
});
