// @vitest-environment node
import { describe, expect, it } from "vitest";
import { flipBit, hex, toHex } from "../../test/bytes";
import { DEFAULT_KDF_PARAMS } from "./argon2";
import { decryptText, encryptText } from "./content";
import {
  createAccountKey,
  createVaultKey,
  deriveAccountKeys,
  generateSalt,
  openVaultKeyForRotation,
} from "./keys";
import { DecryptionError } from "./primitives";
import { computeVerifier, createShareMaterial, deriveLink, openShare } from "./share";
import { VECTORS } from "./vectors";

const V = VECTORS;
const instanceSalt = hex(V.link.instanceSalt);

async function newVault() {
  const { kek } = await deriveAccountKeys("pass", generateSalt(), DEFAULT_KDF_PARAMS);
  const { accountKey } = await createAccountKey(kek);
  return { accountKey, ...(await createVaultKey(accountKey)) };
}

describe("deriveLink", () => {
  it("derives the fixed tag vector from the vault ID and the instance salt", async () => {
    const { tag } = await deriveLink(V.link.vaultId, instanceSalt, V.kdfParams);

    expect(toHex(tag)).toBe(V.link.tag);
  });

  it("gives the same tag whatever hyphens the ID was typed with, and a different one for another case", async () => {
    const plain = await deriveLink("Ab3x9KqT", instanceSalt, DEFAULT_KDF_PARAMS);
    const hyphenated = await deriveLink("-Ab3x-9KqT", instanceSalt, DEFAULT_KDF_PARAMS);
    const lower = await deriveLink("ab3x9kqt", instanceSalt, DEFAULT_KDF_PARAMS);

    expect(toHex(hyphenated.tag)).toBe(toHex(plain.tag));
    expect(toHex(lower.tag)).not.toBe(toHex(plain.tag));
  });

  it("returns a non-extractable link secret", async () => {
    const { linkSecret } = await deriveLink("Ab3x9KqT", instanceSalt, DEFAULT_KDF_PARAMS);

    expect(linkSecret.extractable).toBe(false);
  });

  it("refuses an invalid vault ID", async () => {
    await expect(deriveLink("Ab3x9Kq", instanceSalt, DEFAULT_KDF_PARAMS)).rejects.toThrow(
      RangeError,
    );
  });
});

describe("share material", () => {
  it("computes the fixed verifier vector and opens the fixed share copy of the vault key", async () => {
    const { linkSecret } = await deriveLink(V.link.vaultId, instanceSalt, V.kdfParams);
    const verifier = await computeVerifier(linkSecret, V.share.password, hex(V.share.shareSalt));
    const vaultKey = await openShare(
      linkSecret,
      V.share.password,
      hex(V.share.shareSalt),
      hex(V.share.wrappedVaultKeyShare),
    );

    expect(toHex(verifier)).toBe(V.share.verifier);
    expect(await decryptText(vaultKey, hex(V.text.sealed), V.text)).toBe(V.text.plaintext);
  });

  it("round-trips: the viewer's verifier matches and openShare returns a non-extractable copy of the same vault key", async () => {
    const { vaultKey, extractableVaultKey } = await newVault();
    const { linkSecret } = await deriveLink("Ab3x9KqT", instanceSalt, DEFAULT_KDF_PARAMS);
    const material = await createShareMaterial(linkSecret, "7QK2ZD", extractableVaultKey);

    const viewerLink = await deriveLink("Ab3x-9KqT", instanceSalt, DEFAULT_KDF_PARAMS);
    const verifier = await computeVerifier(viewerLink.linkSecret, "7QK2ZD", material.shareSalt);
    const viewerKey = await openShare(
      viewerLink.linkSecret,
      "7QK2ZD",
      material.shareSalt,
      material.wrappedVK,
    );

    expect(material.shareSalt).toHaveLength(16);
    expect(toHex(verifier)).toBe(toHex(material.verifier));
    expect(viewerKey.extractable).toBe(false);
    const context = { vaultId: "Ab3x9KqT", itemId: "i", rev: 0 };
    expect(
      await decryptText(viewerKey, await encryptText(vaultKey, "shared", context), context),
    ).toBe("shared");
  });

  it("fails for a wrong password: another verifier and an unopenable key", async () => {
    const { extractableVaultKey } = await newVault();
    const { linkSecret } = await deriveLink("Ab3x9KqT", instanceSalt, DEFAULT_KDF_PARAMS);
    const material = await createShareMaterial(linkSecret, "7QK2ZD", extractableVaultKey);

    const verifier = await computeVerifier(linkSecret, "7QK2ZE", material.shareSalt);
    expect(toHex(verifier)).not.toBe(toHex(material.verifier));
    await expect(
      openShare(linkSecret, "7QK2ZE", material.shareSalt, material.wrappedVK),
    ).rejects.toThrow(DecryptionError);
  });

  it("fails for a wrong vault ID even with the right password", async () => {
    const { extractableVaultKey } = await newVault();
    const { linkSecret } = await deriveLink("Ab3x9KqT", instanceSalt, DEFAULT_KDF_PARAMS);
    const material = await createShareMaterial(linkSecret, "7QK2ZD", extractableVaultKey);
    const other = await deriveLink("Ab3x9KqU", instanceSalt, DEFAULT_KDF_PARAMS);

    await expect(
      openShare(other.linkSecret, "7QK2ZD", material.shareSalt, material.wrappedVK),
    ).rejects.toThrow(DecryptionError);
  });

  it("fails after a tampered byte of the wrapped key", async () => {
    const { extractableVaultKey } = await newVault();
    const { linkSecret } = await deriveLink("Ab3x9KqT", instanceSalt, DEFAULT_KDF_PARAMS);
    const material = await createShareMaterial(linkSecret, "7QK2ZD", extractableVaultKey);

    await expect(
      openShare(linkSecret, "7QK2ZD", material.shareSalt, flipBit(material.wrappedVK, 40)),
    ).rejects.toThrow(DecryptionError);
  });

  it("rotates by re-wrapping the same vault key under a new salt and password; the old password no longer opens it", async () => {
    const { accountKey, wrappedVaultKey, extractableVaultKey, vaultKey } = await newVault();
    const { linkSecret } = await deriveLink("Ab3x9KqT", instanceSalt, DEFAULT_KDF_PARAMS);
    const first = await createShareMaterial(linkSecret, "7QK2ZD", extractableVaultKey);

    const forRotation = await openVaultKeyForRotation(accountKey, wrappedVaultKey);
    const second = await createShareMaterial(linkSecret, "M4P9XA", forRotation);

    expect(toHex(second.shareSalt)).not.toBe(toHex(first.shareSalt));
    await expect(
      openShare(linkSecret, "7QK2ZD", second.shareSalt, second.wrappedVK),
    ).rejects.toThrow(DecryptionError);
    const rotated = await openShare(linkSecret, "M4P9XA", second.shareSalt, second.wrappedVK);
    const context = { vaultId: "Ab3x9KqT", itemId: "i", rev: 0 };
    expect(await decryptText(rotated, await encryptText(vaultKey, "same", context), context)).toBe(
      "same",
    );
  });

  it("refuses a non-extractable vault key, which cannot be re-wrapped", async () => {
    const { vaultKey } = await newVault();
    const { linkSecret } = await deriveLink("Ab3x9KqT", instanceSalt, DEFAULT_KDF_PARAMS);

    await expect(createShareMaterial(linkSecret, "7QK2ZD", vaultKey)).rejects.toThrow(TypeError);
  });

  it("refuses a password that is not in canonical form", async () => {
    const { extractableVaultKey } = await newVault();
    const { linkSecret } = await deriveLink("Ab3x9KqT", instanceSalt, DEFAULT_KDF_PARAMS);

    await expect(createShareMaterial(linkSecret, "7qk2zd", extractableVaultKey)).rejects.toThrow(
      RangeError,
    );
    await expect(computeVerifier(linkSecret, "7QK2Z", generateSalt())).rejects.toThrow(RangeError);
  });
});
