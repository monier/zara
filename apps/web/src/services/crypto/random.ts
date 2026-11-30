// CSPRNG helpers. Strings are drawn by rejection sampling so every symbol of the alphabet is
// exactly equally likely (no modulo bias).

import type { Bytes } from "./encoding";

/** Fills a buffer with random bytes; injectable so tests can drive the sampler. */
export type RandomFill = (buffer: Bytes) => void;

const MAX_GET_RANDOM_VALUES = 65536;

export const cryptoFill: RandomFill = (buffer) => {
  for (let o = 0; o < buffer.length; o += MAX_GET_RANDOM_VALUES) {
    crypto.getRandomValues(buffer.subarray(o, o + MAX_GET_RANDOM_VALUES));
  }
};

/** `length` bytes from the platform CSPRNG. */
export function randomBytes(length: number, fill: RandomFill = cryptoFill): Bytes {
  const out = new Uint8Array(length);
  fill(out);
  return out;
}

/** An integer drawn uniformly from `0..n-1` (n ≤ 256), by the same rejection sampling. */
export function randomIndex(n: number, fill: RandomFill = cryptoFill): number {
  if (n < 1 || n > 256) throw new RangeError("The range must be between 1 and 256");
  const limit = 256 - (256 % n);
  for (;;) {
    for (const b of randomBytes(16, fill)) if (b < limit) return b % n;
  }
}

/**
 * `length` symbols drawn uniformly from `alphabet`. A random byte is used only when it is below
 * the largest multiple of the alphabet size that fits in a byte; other bytes are discarded.
 */
export function randomString(
  alphabet: string,
  length: number,
  fill: RandomFill = cryptoFill,
): string {
  const n = alphabet.length;
  if (n < 2 || n > 256) throw new RangeError("Alphabet size must be between 2 and 256");
  const limit = 256 - (256 % n);
  let out = "";
  const buffer = new Uint8Array(Math.max(16, length * 2));
  while (out.length < length) {
    fill(buffer);
    for (const b of buffer) {
      if (b < limit) {
        out += alphabet[b % n];
        if (out.length === length) break;
      }
    }
  }
  return out;
}
