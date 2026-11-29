// @vitest-environment node
import { describe, expect, it } from "vitest";
import {
  SHARE_PASSWORD_ALPHABET,
  VAULT_ID_ALPHABET,
  buildShareLink,
  formatVaultId,
  generateSharePassword,
  generateTemporaryPassword,
  generateVaultId,
  normalizeSharePassword,
  parseShareLink,
  parseVaultId,
  vaultIdFromFragment,
} from "./identifiers";
import { randomString, type RandomFill } from "./random";

/** Counts symbol frequencies over `samples` generated strings. */
function frequencies(generate: () => string, samples: number): Map<string, number> {
  const counts = new Map<string, number>();
  for (let i = 0; i < samples; i++) {
    for (const c of generate()) counts.set(c, (counts.get(c) ?? 0) + 1);
  }
  return counts;
}

describe("generateVaultId", () => {
  it("returns 8 symbols of A–Z a–z 0–9", () => {
    for (let i = 0; i < 1000; i++) expect(generateVaultId()).toMatch(/^[A-Za-z0-9]{8}$/);
  });

  it("draws every symbol uniformly over a large sample (within 12% of the expectation)", () => {
    const samples = 40000;
    const counts = frequencies(generateVaultId, samples);
    const expected = (samples * 8) / VAULT_ID_ALPHABET.length;
    expect([...counts.keys()].sort().join("")).toBe([...VAULT_ID_ALPHABET].sort().join(""));
    for (const n of counts.values()) expect(Math.abs(n - expected) / expected).toBeLessThan(0.12);
  });
});

describe("generateSharePassword", () => {
  it("returns 6 symbols of A–Z 0–9", () => {
    for (let i = 0; i < 1000; i++) expect(generateSharePassword()).toMatch(/^[A-Z0-9]{6}$/);
  });

  it("draws every symbol uniformly over a large sample (within 12% of the expectation)", () => {
    const samples = 40000;
    const counts = frequencies(generateSharePassword, samples);
    const expected = (samples * 6) / SHARE_PASSWORD_ALPHABET.length;
    expect([...counts.keys()].sort().join("")).toBe([...SHARE_PASSWORD_ALPHABET].sort().join(""));
    for (const n of counts.values()) expect(Math.abs(n - expected) / expected).toBeLessThan(0.12);
  });
});

describe("generateTemporaryPassword", () => {
  it("returns 16 symbols of A–Z a–z 0–9, different every time", () => {
    const passwords = new Set(Array.from({ length: 50 }, () => generateTemporaryPassword()));
    expect(passwords.size).toBe(50);
    for (const password of passwords) expect(password).toMatch(/^[A-Za-z0-9]{16}$/);
  });
});

describe("randomString rejection sampling", () => {
  /** A deterministic source that cycles through the given byte values. */
  function cycling(values: number[]): RandomFill {
    let i = 0;
    return (buffer) => {
      for (let j = 0; j < buffer.length; j++) buffer[j] = values[i++ % values.length];
    };
  }

  it("discards the bytes 248–255 for the 62-symbol alphabet, which would bias the first 8 symbols", () => {
    expect(generateVaultId(cycling([248, 249, 250, 251, 252, 253, 254, 255, 0, 61]))).toBe(
      "A9A9A9A9",
    );
  });

  it("discards the bytes 252–255 for the 36-symbol alphabet", () => {
    expect(generateSharePassword(cycling([252, 253, 254, 255, 35, 36]))).toBe("9A9A9A");
  });

  it("maps every accepted byte to symbol byte % size", () => {
    expect(randomString("ab", 4, cycling([0, 1, 2, 3]))).toBe("abab");
  });
});

describe("parseVaultId", () => {
  it.each(["Ab3x9KqT", "Ab3x-9KqT", "-A-b3x9-KqT-", "Ab3x--9KqT"])(
    "accepts %j as Ab3x9KqT",
    (input) => {
      expect(parseVaultId(input)).toBe("Ab3x9KqT");
    },
  );

  it("keeps the case: ab3x9kqt is a different ID", () => {
    expect(parseVaultId("ab3x9kqt")).toBe("ab3x9kqt");
  });

  it.each(["Ab3x9Kq", "Ab3x-9Kq", "Ab3x9KqTz", "Ab3x-9KqTz", "", "--------"])(
    "rejects %j, which does not hold exactly 8 characters",
    (input) => {
      expect(parseVaultId(input)).toBeNull();
    },
  );

  it.each(["Ab3x 9KqT", " Ab3x9KqT", "Ab3x_9KqT", "Ab3x9Kqé", "Ab3x.9KqT"])(
    "rejects %j, which holds a character other than an alphanumeric or a hyphen",
    (input) => {
      expect(parseVaultId(input)).toBeNull();
    },
  );
});

describe("formatVaultId", () => {
  it("shows the ID as xxxx-xxxx whatever hyphens it was typed with", () => {
    expect(formatVaultId("Ab3x9KqT")).toBe("Ab3x-9KqT");
    expect(formatVaultId("-A-b3x9-KqT-")).toBe("Ab3x-9KqT");
  });

  it("throws for an invalid ID", () => {
    expect(() => formatVaultId("short")).toThrow(RangeError);
  });
});

describe("normalizeSharePassword", () => {
  it("accepts lower case and surrounding spaces", () => {
    expect(normalizeSharePassword(" 7qk2zd ")).toBe("7QK2ZD");
  });

  it.each(["7QK2Z", "7QK2ZDX", "7QK-ZD", "7QK ZD"])("rejects %j", (input) => {
    expect(normalizeSharePassword(input)).toBeNull();
  });
});

describe("share links", () => {
  it("builds /v#xxxx-xxxx on the given origin", () => {
    expect(buildShareLink("https://zara.example.test", "Ab3x9KqT")).toBe(
      "https://zara.example.test/v#Ab3x-9KqT",
    );
  });

  it("parses the vault ID back from a link or a fragment", () => {
    expect(parseShareLink("https://zara.example.test/v#Ab3x-9KqT")).toBe("Ab3x9KqT");
    expect(vaultIdFromFragment("#Ab3x-9KqT")).toBe("Ab3x9KqT");
    expect(vaultIdFromFragment("Ab3x9KqT")).toBe("Ab3x9KqT");
  });

  it.each([
    "https://zara.example.test/x#Ab3x-9KqT",
    "https://zara.example.test/v?id=1#Ab3x-9KqT",
    "https://zara.example.test/v#Ab3x-9Kq",
    "https://zara.example.test/v",
    "not a link",
  ])("rejects %j", (link) => {
    expect(parseShareLink(link)).toBeNull();
  });
});
