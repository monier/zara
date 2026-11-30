// Uploading a file (plan section 3.4), owner side only (the viewer chunk never imports it).
//
// The manifest is stored when the upload starts, so an interrupted upload — a reload, a browser
// restart, an instance restart — resumes: dropping the same file again (name, size and
// modification time match an unfinished file of the vault) asks the server which chunks it holds
// and sends only the missing ones — but only after proving the dropped file is the same one: the
// file key FK and the chunk nonces would otherwise seal different plaintext under a reused nonce.
// The proof is the whole-file SHA-256 sealed in the manifest at start (one extra read pass over the
// file, streamed): the dropped file's digest must equal it. Manifests sealed before the digest
// existed fall back to the sampled proof — AES-GCM is deterministic for a key, nonce, plaintext and
// AAD, so up to four stored chunks are re-sealed from the local file and compared byte for byte
// (verifySameFile). Any mismatch, or nothing to compare, discards that upload and starts afresh with
// a new FK (resumeOrRestart). Chunks are read and sealed in a Web Worker, three in flight, each
// retried with exponential backoff; memory stays flat whatever the file size.

import { ApiError } from "./api/client";
import {
  completeFile,
  createFileItem,
  deleteItem,
  getOwnerChunk,
  getUpload,
  putChunk,
  type VaultItem,
} from "./api/vaults";
import {
  createFileManifest,
  encryptFileChunk,
  encryptManifest,
  fromBase64Url,
  sha256OfBlob,
  toBase64Url,
  type FileManifest,
} from "./crypto";
import type { EncryptMessage, InitMessage, WorkerReply } from "./uploadWorker";

/** Chunks sent at once. */
export const UPLOAD_CONCURRENCY = 3;
/** Attempts per chunk before the upload stops (the person can retry; nothing is lost). */
export const CHUNK_ATTEMPTS = 6;
/** First retry delay; doubled after every failure (0.5 s, 1 s, 2 s, 4 s, 8 s). */
export const BACKOFF_MS = 500;

/** Seals chunk `index` of the file being uploaded. */
export interface ChunkEncryptor {
  encrypt(index: number): Promise<Uint8Array<ArrayBuffer>>;
  close(): void;
}

/** An encryptor in a Web Worker; in place when the environment has no workers (unit tests). */
export function createEncryptor(
  file: Blob,
  fileKey: CryptoKey,
  itemId: string,
  manifest: FileManifest,
): ChunkEncryptor {
  if (typeof Worker === "undefined") {
    return {
      encrypt: async (index) =>
        (await encryptFileChunk(file, fileKey, itemId, manifest, index)).ciphertext,
      close: () => undefined,
    };
  }
  const worker = new Worker(new URL("./uploadWorker.ts", import.meta.url), { type: "module" });
  const pending = new Map<
    number,
    { resolve: (b: Uint8Array<ArrayBuffer>) => void; reject: (e: Error) => void }
  >();
  let next = 0;
  worker.onmessage = (event: MessageEvent<WorkerReply>) => {
    const reply = event.data;
    const waiting = pending.get(reply.id);
    if (!waiting) return;
    pending.delete(reply.id);
    if ("ciphertext" in reply) waiting.resolve(new Uint8Array(reply.ciphertext));
    else waiting.reject(new Error(reply.error));
  };
  worker.onerror = () => {
    pending.forEach((p) => p.reject(new Error("worker failed")));
    pending.clear();
  };
  const init: InitMessage = { type: "init", file, fileKey, itemId, manifest };
  worker.postMessage(init);
  return {
    encrypt: (index) =>
      new Promise((resolve, reject) => {
        const id = next++;
        pending.set(id, { resolve, reject });
        const message: EncryptMessage = { type: "encrypt", id, index };
        worker.postMessage(message);
      }),
    close: () => {
      worker.terminate();
      pending.forEach((p) => p.reject(new Error("closed")));
      pending.clear();
    },
  };
}

/** A failure worth retrying: the network, a timeout, a busy or restarting server. */
export function isRetryable(error: unknown): boolean {
  if (!(error instanceof ApiError)) return !(error instanceof DOMException);
  return error.status === 0 || error.status === 408 || error.status === 429 || error.status >= 500;
}

export interface EngineOptions {
  /** Chunk indices still to send, in order. */
  missing: number[];
  encrypt: (index: number) => Promise<Uint8Array<ArrayBuffer>>;
  send: (index: number, ciphertext: Uint8Array<ArrayBuffer>, signal: AbortSignal) => Promise<void>;
  signal: AbortSignal;
  onSent?: (index: number) => void;
  /** Called while waiting before a retry (to show "retrying"). */
  onRetry?: (index: number, attempt: number) => void;
  concurrency?: number;
  attempts?: number;
  backoffMs?: number;
  sleep?: (ms: number, signal: AbortSignal) => Promise<void>;
}

function defaultSleep(ms: number, signal: AbortSignal): Promise<void> {
  return new Promise((resolve, reject) => {
    if (signal.aborted) {
      reject(new DOMException("Aborted", "AbortError"));
      return;
    }
    const timer = setTimeout(resolve, ms);
    signal.addEventListener(
      "abort",
      () => {
        clearTimeout(timer);
        reject(new DOMException("Aborted", "AbortError"));
      },
      { once: true },
    );
  });
}

/**
 * Sends the missing chunks, `concurrency` at a time. Each chunk is sealed once and its send
 * retried with exponential backoff while the failure is retryable; anything else, or the last
 * attempt, stops every sender and rejects. At most `concurrency` sealed chunks exist at once.
 */
export async function runUpload(options: EngineOptions): Promise<void> {
  const {
    missing,
    encrypt,
    send,
    onSent,
    onRetry,
    concurrency = UPLOAD_CONCURRENCY,
    attempts = CHUNK_ATTEMPTS,
    backoffMs = BACKOFF_MS,
    sleep = defaultSleep,
  } = options;
  const stop = new AbortController();
  const signal = AbortSignal.any([options.signal, stop.signal]);
  const queue = [...missing];
  let failure: unknown = null;

  const worker = async () => {
    while (queue.length > 0 && !signal.aborted) {
      const index = queue.shift() as number;
      const ciphertext = await encrypt(index);
      for (let attempt = 1; ; attempt++) {
        if (signal.aborted) return;
        try {
          await send(index, ciphertext, signal);
          onSent?.(index);
          break;
        } catch (error) {
          if (signal.aborted) return;
          if (attempt >= attempts || !isRetryable(error)) throw error;
          onRetry?.(index, attempt);
          await sleep(backoffMs * 2 ** (attempt - 1), signal);
        }
      }
    }
  };

  await Promise.all(
    Array.from({ length: Math.min(concurrency, Math.max(queue.length, 1)) }, () =>
      worker().catch((error: unknown) => {
        if (failure === null) failure = error;
        stop.abort();
      }),
    ),
  );
  if (failure !== null) throw failure;
  if (options.signal.aborted) throw new DOMException("Aborted", "AbortError");
}

/** A file dropped again matches an unfinished upload by name, size and modification time. */
export function matchesUnfinished(
  file: { name: string; size: number; lastModified: number },
  manifest: FileManifest,
): boolean {
  return (
    manifest.name === file.name &&
    manifest.size === file.size &&
    manifest.modified === file.lastModified
  );
}

export interface StartedFile {
  item: VaultItem;
  seq: number;
  manifest: FileManifest;
  fileKey: CryptoKey;
}

/**
 * Starts a file: a fresh file key and manifest (name, type, size, modification time and the
 * whole-file SHA-256 that later proves a resume is the same file), sealed under
 * the vault key for the item id chosen here (revision 1), then the file item with the size and
 * chunk count the server checks against the limits — before any chunk is sent.
 */
export async function startFile(
  serverVaultId: string,
  vaultKey: CryptoKey,
  vaultId: string,
  file: File,
): Promise<StartedFile> {
  const id = crypto.randomUUID();
  const { manifest, fileKey } = await createFileManifest({
    name: file.name,
    type: file.type,
    size: file.size,
    lastModified: file.lastModified,
    sha256: await sha256OfBlob(file),
  });
  const sealed = await encryptManifest(vaultKey, manifest, { vaultId, itemId: id, rev: 1 });
  const { item, seq } = await createFileItem(serverVaultId, {
    id,
    encPayload: toBase64Url(sealed),
    size: manifest.size,
    chunkCount: manifest.chunkCount,
  });
  return { item, seq, manifest, fileKey };
}

/** The chunk indices the server does not hold yet. */
export async function missingChunks(serverVaultId: string, itemId: string): Promise<number[]> {
  const { upload } = await getUpload(serverVaultId, itemId);
  const held = new Set(upload.received);
  return Array.from({ length: upload.chunkCount }, (_, i) => i).filter((i) => !held.has(i));
}

export interface SendFileOptions {
  serverVaultId: string;
  itemId: string;
  file: File;
  fileKey: CryptoKey;
  manifest: FileManifest;
  missing: number[];
  signal: AbortSignal;
  onProgress?: (received: number) => void;
  onRetry?: () => void;
}

/** Sends the missing chunks and completes the file; returns the ready item and the vault's seq. */
export async function sendFile(
  options: SendFileOptions,
): Promise<{ item: VaultItem; seq: number }> {
  const { serverVaultId, itemId, file, fileKey, manifest, missing, signal } = options;
  let received = manifest.chunkCount - missing.length;
  const encryptor = createEncryptor(file, fileKey, itemId, manifest);
  try {
    await runUpload({
      missing,
      signal,
      encrypt: (index) => encryptor.encrypt(index),
      send: async (index, ciphertext, s) => {
        await putChunk(serverVaultId, itemId, index, ciphertext, s);
      },
      onSent: () => {
        received += 1;
        options.onProgress?.(received);
      },
      onRetry: options.onRetry,
    });
  } finally {
    encryptor.close();
  }
  return completeFile(serverVaultId, itemId);
}

/** At most this many received chunks are re-sealed and compared before a resume. */
export const VERIFY_SAMPLES = 4;

/**
 * The received chunks to compare: always the first and the last received one, plus others drawn at
 * random (CSPRNG) up to `max`.
 */
export function verificationSample(received: number[], max = VERIFY_SAMPLES): number[] {
  const sorted = [...new Set(received)].sort((a, b) => a - b);
  if (sorted.length <= max) return sorted;
  const picked = new Set([sorted[0], sorted[sorted.length - 1]]);
  const rest = sorted.slice(1, -1);
  while (picked.size < max && rest.length > 0) {
    const draw = crypto.getRandomValues(new Uint32Array(1))[0] % rest.length;
    picked.add(rest.splice(draw, 1)[0]);
  }
  return [...picked].sort((a, b) => a - b);
}

function sameBytes(a: Uint8Array, b: Uint8Array): boolean {
  if (a.length !== b.length) return false;
  let diff = 0;
  for (let i = 0; i < a.length; i++) diff |= a[i] ^ b[i];
  return diff === 0;
}

export interface VerifyOptions {
  file: Blob;
  fileKey: CryptoKey;
  itemId: string;
  manifest: FileManifest;
  /** Chunk indices the server recorded. */
  received: number[];
  /** The stored ciphertext of chunk `index`. */
  fetchChunk: (index: number) => Promise<Uint8Array>;
  sample?: (received: number[]) => number[];
}

/**
 * Proves `file` is the file whose chunks the server holds: re-seals the sampled received chunks
 * from the local file with the stored FK and compares them byte for byte with what is stored.
 * False when nothing was received (nothing to compare: a chunk sent but never recorded could still
 * sit on the server under FK), on any mismatch, or when a stored chunk cannot be read.
 */
export async function verifySameFile(options: VerifyOptions): Promise<boolean> {
  const { file, fileKey, itemId, manifest, received, fetchChunk } = options;
  if (file.size !== manifest.size || received.length === 0) return false;
  const indices = (options.sample ?? verificationSample)(received);
  for (const index of indices) {
    try {
      const [stored, local] = await Promise.all([
        fetchChunk(index),
        encryptFileChunk(file, fileKey, itemId, manifest, index),
      ]);
      if (!sameBytes(stored, local.ciphertext)) return false;
    } catch {
      return false;
    }
  }
  return true;
}

export type ResumeDecision =
  | { kind: "resume"; missing: number[]; received: number }
  | { kind: "restart"; started: StartedFile; discardedSeq: number };

export interface ResumeOptions {
  serverVaultId: string;
  vaultKey: CryptoKey;
  vaultId: string;
  file: File;
  item: VaultItem;
  manifest: FileManifest;
  fileKey: CryptoKey;
  /** Injected for tests; default to the API. */
  api?: {
    getUpload: typeof getUpload;
    getOwnerChunk: typeof getOwnerChunk;
    deleteItem: typeof deleteItem;
    startFile: typeof startFile;
  };
  sample?: (received: number[]) => number[];
}

/**
 * Whether `file` is the file of `manifest`: by the whole-file digest when the manifest carries one
 * (every byte), otherwise by the sampled re-seal of verifySameFile.
 */
export async function provenSameFile(options: VerifyOptions): Promise<boolean> {
  const { file, manifest } = options;
  if (manifest.sha256 === undefined) return verifySameFile(options);
  if (file.size !== manifest.size) return false;
  const digest = await sha256OfBlob(file);
  return sameBytes(digest, fromBase64Url(manifest.sha256));
}

/**
 * Decides how a file dropped on an unfinished upload continues. Same file (proven by
 * provenSameFile) → resume with the missing chunks only, re-sealed from this verified file.
 * Anything else → the unfinished upload is discarded through the normal delete path (its row and
 * chunks go) and the file starts afresh with a new file key, so no nonce of the old FK ever seals
 * other plaintext.
 */
export async function resumeOrRestart(options: ResumeOptions): Promise<ResumeDecision> {
  const api = options.api ?? { getUpload, getOwnerChunk, deleteItem, startFile };
  const { serverVaultId, item, file, manifest, fileKey } = options;
  const { upload } = await api.getUpload(serverVaultId, item.id);
  const same = await provenSameFile({
    file,
    fileKey,
    itemId: item.id,
    manifest,
    received: upload.received,
    fetchChunk: (index) => api.getOwnerChunk(serverVaultId, item.id, index),
    sample: options.sample,
  });
  if (same) {
    const held = new Set(upload.received);
    const missing = Array.from({ length: upload.chunkCount }, (_, i) => i).filter(
      (i) => !held.has(i),
    );
    return { kind: "resume", missing, received: upload.chunkCount - missing.length };
  }
  const { seq } = await api.deleteItem(serverVaultId, item.id);
  const started = await api.startFile(serverVaultId, options.vaultKey, options.vaultId, file);
  return { kind: "restart", started, discardedSeq: seq };
}
