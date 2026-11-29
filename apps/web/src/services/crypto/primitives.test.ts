// @vitest-environment node
import { describe, expect, it } from "vitest";
import { flipBit, hex, toHex } from "../../test/bytes";
import { utf8 } from "./encoding";
import {
  DATA_KEY_USAGES,
  DecryptionError,
  NONCE_LENGTH,
  TAG_LENGTH,
  hkdfBytes,
  importAesKey,
  open,
  seal,
} from "./primitives";

describe("hkdfBytes", () => {
  it("matches RFC 5869 test case 1", async () => {
    const okm = await hkdfBytes(
      hex("0b".repeat(22)),
      hex("f0f1f2f3f4f5f6f7f8f9"),
      42,
      hex("000102030405060708090a0b0c"),
    );

    expect(toHex(okm)).toBe(
      "3cb25f25faacd57a90434f64d0362f2a2d2d0a90cf1a5a4c5db02d56ecc4c5bf34007208d5b887185865",
    );
  });
});

describe("seal / open", () => {
  const key = () => importAesKey(new Uint8Array(32).fill(7), false, DATA_KEY_USAGES);

  it("round-trips with the layout nonce ‖ ciphertext ‖ tag and a fresh nonce each time", async () => {
    const k = await key();
    const a = await seal(k, utf8("hello"), utf8("aad"));
    const b = await seal(k, utf8("hello"), utf8("aad"));

    expect(a).toHaveLength(NONCE_LENGTH + 5 + TAG_LENGTH);
    expect(toHex(a.subarray(0, NONCE_LENGTH))).not.toBe(toHex(b.subarray(0, NONCE_LENGTH)));
    expect(await open(k, a, utf8("aad"))).toEqual(utf8("hello"));
  });

  it("fails with DecryptionError for any flipped byte, a different AAD or a truncated input", async () => {
    const k = await key();
    const sealed = await seal(k, utf8("hello"), utf8("aad"));

    for (let i = 0; i < sealed.length; i++) {
      await expect(open(k, flipBit(sealed, i), utf8("aad"))).rejects.toThrow(DecryptionError);
    }
    await expect(open(k, sealed, utf8("aae"))).rejects.toThrow(DecryptionError);
    await expect(open(k, sealed.subarray(0, 20), utf8("aad"))).rejects.toThrow(DecryptionError);
  });

  it("refuses keys that are not 32 bytes", async () => {
    await expect(importAesKey(new Uint8Array(16), false, DATA_KEY_USAGES)).rejects.toThrow(
      RangeError,
    );
  });
});
