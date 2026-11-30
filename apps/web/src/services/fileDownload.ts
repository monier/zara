// Downloading a file (plan section 3.4): chunks are fetched in order, each one verified as it is
// decrypted, and written out as they come — never the whole file in memory, except on the last
// fallback for files under 256 MiB. In order of preference:
//   1. the File System Access API (showSaveFilePicker): decrypted straight to the chosen file;
//   2. a temporary file in the origin-private file system, then a normal download of it;
//   3. in memory, only below MEMORY_LIMIT.
// When none applies the caller shows a clear message instead of failing midway. Any failure or a
// cancel aborts the writer and removes what was written: no partial file is left behind.
//
// This module has no upload code: the viewer's lazy chunk imports it.

import { DecryptionError, decryptFileChunks, type FileManifest } from "./crypto";

/** Largest file the in-memory fallback accepts. */
export const MEMORY_LIMIT = 256 * 1024 * 1024;

/** Prefix of the temporary files in the origin-private file system. */
const TEMP_PREFIX = "zara-download-";
/** How long a finished temporary file stays for the browser's download to read it. */
const TEMP_KEEP_MS = 120_000;

export type SaveStrategy = "picker" | "private" | "memory";

/** The download was cancelled (by the person, or by closing the picker). */
export class DownloadCancelled extends Error {
  constructor() {
    super("Download cancelled");
    this.name = "DownloadCancelled";
  }
}

/** No way to save this file in this browser (old browser, large file). */
export class DownloadUnsupported extends Error {
  constructor() {
    super("Download not supported");
    this.name = "DownloadUnsupported";
  }
}

// The few File System Access shapes used here (not all are in TypeScript's DOM library).
interface Writable {
  write(data: Uint8Array<ArrayBuffer>): Promise<void>;
  close(): Promise<void>;
  abort(): Promise<void>;
}
interface FileHandle {
  createWritable(): Promise<Writable>;
  getFile(): Promise<File>;
  remove?: () => Promise<void>;
}
interface DirectoryHandle {
  getFileHandle(name: string, options?: { create?: boolean }): Promise<FileHandle>;
  removeEntry(name: string): Promise<void>;
  keys?: () => AsyncIterable<string>;
}

/** What the strategies need from the browser; tests pass their own. */
export interface SaveEnvironment {
  showSaveFilePicker?: (options: { suggestedName: string }) => Promise<FileHandle>;
  privateDirectory?: () => Promise<DirectoryHandle>;
  /** Hands a finished Blob to the browser's download. */
  save: (blob: Blob, name: string) => void;
}

/** The browser's own environment. */
export function browserEnvironment(): SaveEnvironment {
  const w = window as unknown as {
    showSaveFilePicker?: (options: { suggestedName: string }) => Promise<FileHandle>;
  };
  const storage = navigator.storage as
    (StorageManager & { getDirectory?: () => Promise<DirectoryHandle> }) | undefined;
  return {
    showSaveFilePicker:
      typeof w.showSaveFilePicker === "function" ? w.showSaveFilePicker.bind(window) : undefined,
    privateDirectory:
      storage && typeof storage.getDirectory === "function"
        ? storage.getDirectory.bind(storage)
        : undefined,
    save: saveBlob,
  };
}

/**
 * Starts the browser's download of a Blob. The type is always application/octet-stream, so the
 * decrypted content is saved, never opened in the app's origin.
 */
export function saveBlob(blob: Blob, name: string): void {
  const url = URL.createObjectURL(
    blob.type === "application/octet-stream"
      ? blob
      : new Blob([blob], { type: "application/octet-stream" }),
  );
  const a = document.createElement("a");
  a.href = url;
  a.download = name || "download";
  a.rel = "noopener";
  document.body.append(a);
  a.click();
  a.remove();
  window.setTimeout(() => URL.revokeObjectURL(url), TEMP_KEEP_MS);
}

/** The strategies this environment can use for a file of `size` bytes, best first. */
export function strategiesFor(size: number, env: SaveEnvironment): SaveStrategy[] {
  const out: SaveStrategy[] = [];
  if (env.showSaveFilePicker) out.push("picker");
  if (env.privateDirectory) out.push("private");
  if (size < MEMORY_LIMIT) out.push("memory");
  return out;
}

export interface DownloadOptions {
  manifest: FileManifest;
  fileKey: CryptoKey;
  itemId: string;
  /** Fetches chunk `index`'s ciphertext. */
  fetchChunk: (index: number, signal: AbortSignal) => Promise<Uint8Array>;
  signal: AbortSignal;
  onProgress?: (done: number, total: number) => void;
  env?: SaveEnvironment;
}

/** Ciphertext chunks in order, the next one fetched while the current one is decrypted. */
async function* fetchInOrder(
  count: number,
  fetchChunk: DownloadOptions["fetchChunk"],
  signal: AbortSignal,
  onFetched: (done: number) => void,
): AsyncGenerator<Uint8Array> {
  let next: Promise<Uint8Array> | null = count > 0 ? fetchChunk(0, signal) : null;
  for (let index = 0; index < count; index++) {
    const current = next as Promise<Uint8Array>;
    next = index + 1 < count ? fetchChunk(index + 1, signal) : null;
    // A prefetch that fails while the current chunk is in use must not go unhandled.
    next?.catch(() => undefined);
    const chunk = await current;
    if (signal.aborted) throw new DownloadCancelled();
    yield chunk;
    onFetched(index + 1);
  }
}

/** Decrypts every chunk and hands each plaintext chunk to `write`, in order. */
async function pump(options: DownloadOptions, write: (plain: Uint8Array) => Promise<void>) {
  const { manifest, fileKey, itemId, fetchChunk, signal, onProgress } = options;
  onProgress?.(0, manifest.chunkCount);
  const chunks = fetchInOrder(manifest.chunkCount, fetchChunk, signal, (done) =>
    onProgress?.(done, manifest.chunkCount),
  );
  for await (const plain of decryptFileChunks(chunks, fileKey, itemId, manifest)) {
    if (signal.aborted) throw new DownloadCancelled();
    await write(plain);
  }
}

function asCancel(error: unknown, signal: AbortSignal): unknown {
  if (signal.aborted) return new DownloadCancelled();
  if (error instanceof DOMException && error.name === "AbortError") return new DownloadCancelled();
  return error;
}

async function viaPicker(options: DownloadOptions, handle: FileHandle): Promise<void> {
  const writable = await handle.createWritable();
  try {
    await pump(options, (plain) => writable.write(plain as Uint8Array<ArrayBuffer>));
    await writable.close();
  } catch (error) {
    await writable.abort().catch(() => undefined);
    // The picker created the file empty: remove it rather than leave an empty or partial file.
    // (An existing file chosen for overwrite keeps its old content: abort discards our writes.)
    const left = await handle.getFile().catch(() => null);
    if (left && left.size === 0) await handle.remove?.().catch(() => undefined);
    throw asCancel(error, options.signal);
  }
}

/**
 * Removes a private file, retrying briefly: right after a writable stream is aborted the browser
 * may still hold the file (its swap file is released asynchronously) and refuse the removal, which
 * would leave decrypted bytes behind.
 */
export async function removePrivateEntry(root: DirectoryHandle, name: string, tries = 25) {
  for (let i = 0; i < tries; i++) {
    try {
      await root.removeEntry(name);
      return;
    } catch (error) {
      if (error instanceof DOMException && error.name === "NotFoundError") return;
      await new Promise((resolve) => setTimeout(resolve, Math.min(100 * (i + 1), 500)));
    }
  }
}

async function viaPrivateFile(options: DownloadOptions, root: DirectoryHandle): Promise<void> {
  // Leftovers of an earlier session (a closed tab) go first.
  if (root.keys) {
    for await (const name of root.keys()) {
      if (name.startsWith(TEMP_PREFIX)) await root.removeEntry(name).catch(() => undefined);
    }
  }
  const name = `${TEMP_PREFIX}${crypto.randomUUID()}`;
  // The temporary file is created with the first verified chunk: a download refused at its first
  // chunk (altered, swapped, missing) never creates one, so nothing can be left behind.
  const temp: { handle: FileHandle | null; writable: Writable | null } = {
    handle: null,
    writable: null,
  };
  const open = async (): Promise<{ handle: FileHandle; writable: Writable }> => {
    const handle = temp.handle ?? (await root.getFileHandle(name, { create: true }));
    temp.handle = handle;
    const writable = temp.writable ?? (await handle.createWritable());
    temp.writable = writable;
    return { handle, writable };
  };
  try {
    await pump(options, async (plain) =>
      (await open()).writable.write(plain as Uint8Array<ArrayBuffer>),
    );
    const { handle, writable } = await open();
    await writable.close();
    temp.writable = null;
    const env = options.env ?? browserEnvironment();
    env.save(await handle.getFile(), options.manifest.name);
    // The browser reads the file for its download; it is removed shortly after.
    setTimeout(() => void root.removeEntry(name).catch(() => undefined), TEMP_KEEP_MS);
  } catch (error) {
    if (temp.handle) {
      await temp.writable?.abort().catch(() => undefined);
      await removePrivateEntry(root, name);
    }
    throw asCancel(error, options.signal);
  }
}

async function viaMemory(options: DownloadOptions, env: SaveEnvironment): Promise<void> {
  const parts: Uint8Array<ArrayBuffer>[] = [];
  try {
    await pump(options, async (plain) => {
      parts.push(plain as Uint8Array<ArrayBuffer>);
    });
  } catch (error) {
    parts.length = 0;
    throw asCancel(error, options.signal);
  }
  env.save(new Blob(parts, { type: "application/octet-stream" }), options.manifest.name);
}

/**
 * Downloads and verifies a file with the best strategy available. Call it straight from the
 * click: the save picker needs the user's gesture. Throws `DownloadCancelled`,
 * `DownloadUnsupported`, `DecryptionError` (a chunk altered, swapped, missing or extra — nothing
 * is saved) or the fetch's error.
 */
export async function downloadFile(options: DownloadOptions): Promise<SaveStrategy> {
  const env = options.env ?? browserEnvironment();
  const strategies = strategiesFor(options.manifest.size, env);
  if (strategies.length === 0) throw new DownloadUnsupported();
  for (const strategy of strategies) {
    if (strategy === "picker" && env.showSaveFilePicker) {
      let handle: FileHandle;
      try {
        handle = await env.showSaveFilePicker({ suggestedName: options.manifest.name });
      } catch (error) {
        if (error instanceof DOMException && error.name === "AbortError")
          throw new DownloadCancelled();
        continue; // not allowed here (no gesture, policy): the next strategy
      }
      await viaPicker(options, handle);
      return strategy;
    }
    if (strategy === "private" && env.privateDirectory) {
      let root: DirectoryHandle;
      try {
        root = await env.privateDirectory();
        // Some browsers expose the private file system without writable streams.
        const probe = await root.getFileHandle(`${TEMP_PREFIX}probe`, { create: true });
        const supported = typeof probe.createWritable === "function";
        await removePrivateEntry(root, `${TEMP_PREFIX}probe`);
        if (!supported) continue;
      } catch {
        continue;
      }
      await viaPrivateFile({ ...options, env }, root);
      return strategy;
    }
    if (strategy === "memory") {
      await viaMemory(options, env);
      return strategy;
    }
  }
  throw new DownloadUnsupported();
}

export { DecryptionError };
