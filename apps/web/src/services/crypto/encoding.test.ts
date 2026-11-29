// @vitest-environment node
import { describe, expect, it } from "vitest";
import { hex } from "../../test/bytes";
import {
  bytesEqual,
  fromBase64Url,
  fromUtf8,
  lengthPrefixed,
  toBase64Url,
  uintBE,
  utf8,
} from "./encoding";

describe("base64url", () => {
  // RFC 4648 section 10 vectors, without padding.
  const rfc4648: [string, string][] = [
    ["", ""],
    ["f", "Zg"],
    ["fo", "Zm8"],
    ["foo", "Zm9v"],
    ["foob", "Zm9vYg"],
    ["fooba", "Zm9vYmE"],
    ["foobar", "Zm9vYmFy"],
  ];

  it.each(rfc4648)("encodes %j as the RFC 4648 vector %j", (plain, encoded) => {
    expect(toBase64Url(utf8(plain))).toBe(encoded);
    expect(fromUtf8(fromBase64Url(encoded))).toBe(plain);
  });

  it("uses the URL-safe alphabet for bytes that map to + and /", () => {
    expect(toBase64Url(hex("fbff"))).toBe("-_8");
    expect(fromBase64Url("-_8")).toEqual(hex("fbff"));
  });

  it("round-trips every byte value", () => {
    const all = Uint8Array.from({ length: 256 }, (_, i) => i);
    expect(fromBase64Url(toBase64Url(all))).toEqual(all);
  });

  it.each(["Zg==", "Zm9v+", "Zm9v/", "Zm 9v", "Z", "Zh"])(
    "rejects the malformed input %j",
    (bad) => {
      expect(() => fromBase64Url(bad)).toThrow(SyntaxError);
    },
  );
});

describe("utf8", () => {
  it("encodes and decodes non-ASCII text", () => {
    expect(utf8("é€")).toEqual(hex("c3a9e282ac"));
    expect(fromUtf8(hex("c3a9e282ac"))).toBe("é€");
  });

  it("rejects malformed UTF-8 instead of replacing it", () => {
    expect(() => fromUtf8(hex("c3"))).toThrow();
  });
});

describe("uintBE", () => {
  it("writes big-endian integers of the requested width", () => {
    expect(uintBE(1, 4)).toEqual(hex("00000001"));
    expect(uintBE(0x0102030405, 8)).toEqual(hex("0000000102030405"));
  });

  it("rejects values that do not fit, negatives and fractions", () => {
    expect(() => uintBE(256, 1)).toThrow(RangeError);
    expect(() => uintBE(-1, 4)).toThrow(RangeError);
    expect(() => uintBE(1.5, 4)).toThrow(RangeError);
  });
});

describe("lengthPrefixed", () => {
  it("prefixes every part with its 4-byte big-endian length", () => {
    expect(lengthPrefixed("ab", hex("ff"))).toEqual(hex("00000002616200000001ff"));
  });

  it("never lets two different splits of the same bytes collide", () => {
    expect(lengthPrefixed("ab", "c")).not.toEqual(lengthPrefixed("a", "bc"));
  });
});

describe("bytesEqual", () => {
  it("compares content and length", () => {
    expect(bytesEqual(hex("0102"), hex("0102"))).toBe(true);
    expect(bytesEqual(hex("0102"), hex("0103"))).toBe(false);
    expect(bytesEqual(hex("01"), hex("0102"))).toBe(false);
  });
});
