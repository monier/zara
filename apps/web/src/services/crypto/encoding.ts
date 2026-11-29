// Encoding helpers: base64url without padding, strict UTF-8, fixed-width integers and the
// length-prefixed concatenation that every "a ‖ b ‖ c" of plan section 3 uses.

/** Bytes backed by a plain ArrayBuffer, the shape WebCrypto accepts as a BufferSource. */
export type Bytes = Uint8Array<ArrayBuffer>;

const encoder = new TextEncoder();
const decoder = new TextDecoder("utf-8", { fatal: true, ignoreBOM: true });

/** UTF-8 encoding of a string. */
export function utf8(text: string): Bytes {
  return encoder.encode(text);
}

/** Strict UTF-8 decoding: throws on malformed input instead of inserting U+FFFD. */
export function fromUtf8(bytes: Uint8Array): string {
  return decoder.decode(bytes);
}

const B64URL = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_";
const B64URL_INDEX = new Map([...B64URL].map((c, i) => [c, i]));

/** base64url without padding (RFC 4648 section 5). */
export function toBase64Url(bytes: Uint8Array): string {
  let out = "";
  let i = 0;
  for (; i + 2 < bytes.length; i += 3) {
    const n = (bytes[i] << 16) | (bytes[i + 1] << 8) | bytes[i + 2];
    out += B64URL[n >> 18] + B64URL[(n >> 12) & 63] + B64URL[(n >> 6) & 63] + B64URL[n & 63];
  }
  const rest = bytes.length - i;
  if (rest === 1) {
    const n = bytes[i] << 16;
    out += B64URL[n >> 18] + B64URL[(n >> 12) & 63];
  } else if (rest === 2) {
    const n = (bytes[i] << 16) | (bytes[i + 1] << 8);
    out += B64URL[n >> 18] + B64URL[(n >> 12) & 63] + B64URL[(n >> 6) & 63];
  }
  return out;
}

/**
 * Strict base64url decoding: no padding, no whitespace, no standard-alphabet characters, and the
 * unused trailing bits must be zero, so every byte string has exactly one accepted encoding.
 */
export function fromBase64Url(text: string): Bytes {
  if (text.length % 4 === 1) throw new SyntaxError("Invalid base64url length");
  const values = new Array<number>(text.length);
  for (let i = 0; i < text.length; i++) {
    const v = B64URL_INDEX.get(text[i]);
    if (v === undefined) throw new SyntaxError("Invalid base64url character");
    values[i] = v;
  }
  const out = new Uint8Array(Math.floor((text.length * 3) / 4));
  let o = 0;
  let i = 0;
  for (; i + 3 < values.length; i += 4) {
    const n = (values[i] << 18) | (values[i + 1] << 12) | (values[i + 2] << 6) | values[i + 3];
    out[o++] = n >> 16;
    out[o++] = (n >> 8) & 255;
    out[o++] = n & 255;
  }
  const rest = values.length - i;
  if (rest === 2) {
    if (values[i + 1] & 15) throw new SyntaxError("Non-canonical base64url");
    out[o] = (values[i] << 2) | (values[i + 1] >> 4);
  } else if (rest === 3) {
    if (values[i + 2] & 3) throw new SyntaxError("Non-canonical base64url");
    const n = (values[i] << 10) | (values[i + 1] << 4) | (values[i + 2] >> 2);
    out[o] = n >> 8;
    out[o + 1] = n & 255;
  }
  return out;
}

/** Plain concatenation (used only for fixed layouts such as nonce ‖ ciphertext). */
export function concatBytes(...parts: Uint8Array[]): Bytes {
  const out = new Uint8Array(parts.reduce((n, p) => n + p.length, 0));
  let o = 0;
  for (const p of parts) {
    out.set(p, o);
    o += p.length;
  }
  return out;
}

/** Unsigned big-endian integer of `width` bytes (1 to 8). Throws when the value does not fit. */
export function uintBE(value: number, width: number): Bytes {
  if (!Number.isSafeInteger(value) || value < 0)
    throw new RangeError("Expected a safe unsigned integer");
  if (width < 1 || width > 8 || (width < 7 && value >= 2 ** (8 * width))) {
    throw new RangeError("Integer does not fit the requested width");
  }
  const out = new Uint8Array(width);
  let v = BigInt(value);
  for (let i = width - 1; i >= 0; i--) {
    out[i] = Number(v & 255n);
    v >>= 8n;
  }
  return out;
}

/**
 * Length-prefixed concatenation: each part is written as a 4-byte big-endian length followed by
 * its bytes. Unlike plain concatenation it is injective, so ("ab", "c") and ("a", "bc") never
 * collide. Strings are encoded as UTF-8.
 */
export function lengthPrefixed(...parts: (Uint8Array | string)[]): Bytes {
  return concatBytes(
    ...parts.flatMap((p) => {
      const bytes = typeof p === "string" ? utf8(p) : p;
      return [uintBE(bytes.length, 4), bytes];
    }),
  );
}

/** Constant-time equality of two byte strings (length is not secret). */
export function bytesEqual(a: Uint8Array, b: Uint8Array): boolean {
  if (a.length !== b.length) return false;
  let diff = 0;
  for (let i = 0; i < a.length; i++) diff |= a[i] ^ b[i];
  return diff === 0;
}
