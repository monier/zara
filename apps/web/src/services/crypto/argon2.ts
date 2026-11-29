// Argon2id through hash-wasm, loaded on demand so the WebAssembly module is a separate chunk that
// only the screens that need it fetch (the CSP allows 'wasm-unsafe-eval' for this alone).

import type { Bytes } from "./encoding";

/** Argon2id cost parameters, as stored with an account (`users.kdf_params`) and served by `/config`. */
export interface KdfParams {
  algorithm: "argon2id";
  /** Memory in KiB. */
  memoryKiB: number;
  /** Passes over memory. */
  iterations: number;
  /** Lanes. */
  parallelism: number;
}

/** Plan section 3: 64 MiB, 3 passes, one lane, 32-byte output. */
export const DEFAULT_KDF_PARAMS: Readonly<KdfParams> = Object.freeze({
  algorithm: "argon2id",
  memoryKiB: 65536,
  iterations: 3,
  parallelism: 1,
});

export const ARGON2_OUTPUT_LENGTH = 32;
const MIN_SALT_LENGTH = 16;
const MAX_MEMORY_KIB = 1048576;
const MAX_ITERATIONS = 10;
const MAX_PARALLELISM = 4;

/**
 * Rejects parameters weaker than the plan's defaults (a downgrade by a stored or served value) and
 * absurdly expensive ones (a denial of service on the browser).
 */
export function assertKdfParams(params: KdfParams): void {
  const ok =
    params.algorithm === "argon2id" &&
    Number.isInteger(params.memoryKiB) &&
    Number.isInteger(params.iterations) &&
    Number.isInteger(params.parallelism) &&
    params.memoryKiB >= DEFAULT_KDF_PARAMS.memoryKiB &&
    params.memoryKiB <= MAX_MEMORY_KIB &&
    params.iterations >= DEFAULT_KDF_PARAMS.iterations &&
    params.iterations <= MAX_ITERATIONS &&
    params.parallelism >= 1 &&
    params.parallelism <= MAX_PARALLELISM;
  if (!ok) throw new RangeError("Unacceptable key-derivation parameters");
}

/** Raw Argon2id (version 0x13) with no parameter floor — for reference-vector tests only. */
export async function argon2idRaw(
  password: Uint8Array,
  salt: Uint8Array,
  options: { memoryKiB: number; iterations: number; parallelism: number; hashLength: number },
): Promise<Bytes> {
  const { argon2id } = await import("hash-wasm");
  const out = await argon2id({
    password,
    salt,
    memorySize: options.memoryKiB,
    iterations: options.iterations,
    parallelism: options.parallelism,
    hashLength: options.hashLength,
    outputType: "binary",
  });
  return new Uint8Array(out);
}

/** Argon2id with checked parameters and a 32-byte output. */
export async function argon2id(
  password: Uint8Array,
  salt: Uint8Array,
  params: KdfParams,
): Promise<Bytes> {
  assertKdfParams(params);
  if (salt.length < MIN_SALT_LENGTH) throw new RangeError("Salt must be at least 16 bytes");
  return argon2idRaw(password, salt, { ...params, hashLength: ARGON2_OUTPUT_LENGTH });
}
