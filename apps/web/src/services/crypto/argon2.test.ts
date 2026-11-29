// @vitest-environment node
import { describe, expect, it } from "vitest";
import { toHex } from "../../test/bytes";
import { DEFAULT_KDF_PARAMS, argon2id, argon2idRaw, assertKdfParams } from "./argon2";
import { utf8 } from "./encoding";

describe("argon2id", () => {
  it("matches the Argon2 reference implementation's Argon2id vector (password/somesalt, t=2, m=64 MiB, p=1)", async () => {
    const out = await argon2idRaw(utf8("password"), utf8("somesalt"), {
      memoryKiB: 65536,
      iterations: 2,
      parallelism: 1,
      hashLength: 32,
    });

    expect(toHex(out)).toBe("09316115d5cf24ed5a15a31a3ba326e5cf32edc24702987c02b6566f61913cf7");
  });

  it("uses the plan's parameters by default: 64 MiB, 3 passes, one lane", () => {
    expect(DEFAULT_KDF_PARAMS).toEqual({
      algorithm: "argon2id",
      memoryKiB: 65536,
      iterations: 3,
      parallelism: 1,
    });
  });

  it("returns 32 bytes and depends on the salt", async () => {
    const a = await argon2id(utf8("x"), new Uint8Array(16), DEFAULT_KDF_PARAMS);
    const b = await argon2id(utf8("x"), new Uint8Array(16).fill(1), DEFAULT_KDF_PARAMS);

    expect(a).toHaveLength(32);
    expect(toHex(a)).not.toBe(toHex(b));
  });

  it("refuses a salt shorter than 16 bytes", async () => {
    await expect(argon2id(utf8("x"), new Uint8Array(8), DEFAULT_KDF_PARAMS)).rejects.toThrow(
      RangeError,
    );
  });
});

describe("assertKdfParams", () => {
  it.each([
    { ...DEFAULT_KDF_PARAMS, memoryKiB: 32768 },
    { ...DEFAULT_KDF_PARAMS, iterations: 2 },
    { ...DEFAULT_KDF_PARAMS, parallelism: 0 },
    { ...DEFAULT_KDF_PARAMS, memoryKiB: 4194304 },
    { ...DEFAULT_KDF_PARAMS, iterations: 1000 },
    { ...DEFAULT_KDF_PARAMS, iterations: 3.5 },
    { ...DEFAULT_KDF_PARAMS, algorithm: "argon2i" as "argon2id" },
  ])("rejects a downgraded or abusive parameter set %#", (params) => {
    expect(() => assertKdfParams(params)).toThrow(RangeError);
  });

  it("accepts stronger parameters than the defaults", () => {
    expect(() =>
      assertKdfParams({ ...DEFAULT_KDF_PARAMS, memoryKiB: 131072, iterations: 4 }),
    ).not.toThrow();
  });
});
