import { createHash, randomBytes, randomUUID } from "node:crypto";
import { existsSync } from "node:fs";
import { readdir, readFile, writeFile } from "node:fs/promises";
import path from "node:path";
import { expect, type Locator, type Page } from "@playwright/test";
import { CSRF } from "./accounts";
import { BASE_URL } from "./artifacts";
import { query } from "./db";
import type { OwnerApi } from "./vaults";

// Files slice helpers. Test files are small (a few KiB) plus one multi-chunk file of three 4 MiB
// chunks; the 2 GiB path is proven by Go and unit tests with declared sizes and streams.

export const MiB = 1024 ** 2;
export const CHUNK = 4 * MiB;
export const TAG = 16;

/** The chunk volume the API instances share (mounted read-write into the e2e runner). */
export const BLOB_DIR = process.env.E2E_BLOB_DIR ?? "/blobs";

/** Deterministic, recognisable content: `marker` repeated, then a counter pattern, `size` bytes. */
export function fileContent(size: number, marker: string): Buffer {
  const out = Buffer.alloc(size);
  const head = Buffer.from(marker);
  for (let i = 0; i < size; i++) out[i] = (i * 131 + 17) & 255;
  for (let i = 0; i + head.length <= Math.min(size, 64 * 1024); i += 4096) head.copy(out, i);
  return out;
}

export const sha256 = (b: Buffer | Uint8Array) => createHash("sha256").update(b).digest("hex");

/** Number of chunks of a file of `size` bytes (an empty file has one). */
export const chunkCount = (size: number) => Math.max(1, Math.ceil(size / CHUNK));

/** Ciphertext length of chunk `index`. */
export function chunkLength(size: number, index: number): number {
  const count = chunkCount(size);
  return index < count - 1 ? CHUNK + TAG : size - (count - 1) * CHUNK + TAG;
}

/** The chunk directory of a file item, and its chunk files. */
export const itemDir = (vaultId: string, itemId: string) => path.join(BLOB_DIR, vaultId, itemId);

export async function chunkFiles(vaultId: string, itemId: string): Promise<string[]> {
  const dir = itemDir(vaultId, itemId);
  if (!existsSync(dir)) return [];
  return (await readdir(dir)).sort();
}

export const vaultDirExists = (vaultId: string) => existsSync(path.join(BLOB_DIR, vaultId));

/** Every stored chunk of a vault, concatenated (to look for plaintext). */
export async function storedBytes(vaultId: string): Promise<Buffer> {
  const parts: Buffer[] = [];
  const root = path.join(BLOB_DIR, vaultId);
  if (!existsSync(root)) return Buffer.alloc(0);
  for (const item of await readdir(root)) {
    for (const chunk of await readdir(path.join(root, item))) {
      parts.push(await readFile(path.join(root, item, chunk)));
    }
  }
  return Buffer.concat(parts);
}

/** The file items of a vault, from the database. */
export async function fileRows(vaultId: string) {
  return query<{ id: string; state: string; chunk_count: number; chunks_received: Buffer }>(
    `SELECT id, state, chunk_count, chunks_received FROM vault_items
      WHERE vault_id = $1 AND type = 'file' ORDER BY position`,
    [vaultId],
  );
}

/** Indices of the chunks the server recorded (PostgreSQL get_bit numbering). */
export function receivedIndices(bitmap: Buffer, count: number): number[] {
  const out: number[] = [];
  for (let i = 0; i < count; i++) if (bitmap[i >> 3] & (1 << (i & 7))) out.push(i);
  return out;
}

/** Changes one byte of a stored chunk in place. */
export async function tamperChunk(vaultId: string, itemId: string, index: number) {
  const file = path.join(itemDir(vaultId, itemId), String(index));
  const bytes = await readFile(file);
  const original = Buffer.from(bytes);
  bytes[100] ^= 0x01;
  await writeFile(file, bytes);
  return () => writeFile(file, original);
}

/** Swaps two stored chunks (same length: two full chunks). */
export async function swapChunks(vaultId: string, itemId: string, a: number, b: number) {
  const fa = path.join(itemDir(vaultId, itemId), String(a));
  const fb = path.join(itemDir(vaultId, itemId), String(b));
  const [ba, bb] = [await readFile(fa), await readFile(fb)];
  await writeFile(fa, bb);
  await writeFile(fb, ba);
  return async () => {
    await writeFile(fa, ba);
    await writeFile(fb, bb);
  };
}

/** API file uploads with random ciphertext of the right lengths (server rules only). */
export class FileApi {
  constructor(readonly owner: OwnerApi) {}

  async create(vaultId: string, size: number, extra: Record<string, unknown> = {}) {
    const id = randomUUID();
    const response = await this.owner.call("POST", `/api/v1/vaults/${vaultId}/items`, {
      id,
      type: "file",
      encPayload: randomBytes(120).toString("base64url"),
      size,
      chunkCount: chunkCount(size),
      ...extra,
    });
    return { id, response };
  }

  async createOk(vaultId: string, size: number) {
    const { id, response } = await this.create(vaultId, size);
    expect(response.status(), await response.text()).toBe(201);
    return id;
  }

  /**
   * Sends a chunk with Node's fetch (not the logged request context: a 4 MiB body would bloat the
   * API log). `baseURL` picks the instance (E2E_PEER_URL for "another instance").
   */
  async put(vaultId: string, itemId: string, index: number, body: Buffer, baseURL = BASE_URL) {
    const response = await fetch(
      `${baseURL}/api/v1/vaults/${vaultId}/items/${itemId}/chunks/${index}`,
      {
        method: "PUT",
        headers: { Cookie: this.owner.cookie, ...CSRF, "Content-Type": "application/octet-stream" },
        body: new Uint8Array(body),
      },
    );
    return { status: response.status, body: (await response.json()) as Record<string, unknown> };
  }

  upload(vaultId: string, itemId: string, baseURL?: string) {
    return this.owner.api.get(`${baseURL ?? ""}/api/v1/vaults/${vaultId}/items/${itemId}/upload`, {
      headers: { Cookie: this.owner.cookie },
    });
  }

  complete(vaultId: string, itemId: string, baseURL?: string) {
    return this.owner.api.post(
      `${baseURL ?? ""}/api/v1/vaults/${vaultId}/items/${itemId}/complete`,
      {
        headers: { Cookie: this.owner.cookie, ...CSRF },
      },
    );
  }

  /** Downloads a chunk as the owner (Node's fetch: binary bodies stay out of the API log). */
  async chunk(vaultId: string, itemId: string, index: number) {
    const response = await fetch(
      `${BASE_URL}/api/v1/vaults/${vaultId}/items/${itemId}/chunks/${index}`,
      {
        headers: { Cookie: this.owner.cookie },
      },
    );
    return { status: response.status, body: Buffer.from(await response.arrayBuffer()) };
  }
}

/** A viewer's chunk download with its cookies (Node's fetch). */
export async function viewerChunk(tag: string, itemId: string, index: number, cookie: string) {
  const response = await fetch(`${BASE_URL}/api/v1/share/${tag}/items/${itemId}/chunks/${index}`, {
    headers: { Cookie: cookie },
  });
  return { status: response.status, body: Buffer.from(await response.arrayBuffer()) };
}

/** Random ciphertext of the length chunk `index` of a `size`-byte file needs. */
export const randomChunk = (size: number, index: number) => randomBytes(chunkLength(size, index));

/**
 * Drops files on the owner's drop area, built inside the page from a deterministic generator so the
 * same file (name, size, modification time, content) can be dropped again after a reload.
 */
export async function dropFiles(
  page: Page,
  dropArea: Locator,
  files: { name: string; size: number; marker: string; lastModified: number }[],
) {
  const dataTransfer = await page.evaluateHandle((specs) => {
    const dt = new DataTransfer();
    for (const spec of specs) {
      const bytes = new Uint8Array(spec.size);
      for (let i = 0; i < spec.size; i++) bytes[i] = (i * 131 + 17) & 255;
      const head = new TextEncoder().encode(spec.marker);
      for (let i = 0; i + head.length <= Math.min(spec.size, 64 * 1024); i += 4096)
        bytes.set(head, i);
      dt.items.add(
        new File([bytes], spec.name, {
          type: "application/octet-stream",
          lastModified: spec.lastModified,
        }),
      );
    }
    return dt;
  }, files);
  await dropArea.dispatchEvent("dragover", { dataTransfer });
  await dropArea.dispatchEvent("drop", { dataTransfer });
}

/** Removes the File System Access API from a browser context (the private-file fallback then). */
export const WITHOUT_PICKER = `delete window.showSaveFilePicker;`;

/**
 * Replaces showSaveFilePicker with one that "picks" a file in the origin-private file system,
 * named picked-<suggested name>, so the test can read back what the picker path wrote.
 */
export const FAKE_PICKER = `window.showSaveFilePicker = async ({ suggestedName }) => {
  const root = await navigator.storage.getDirectory();
  return root.getFileHandle("picked-" + suggestedName, { create: true });
};`;

/** SHA-256 (hex) of a file in the page's origin-private file system, or null when absent. */
export async function privateFileHash(page: Page, name: string): Promise<string | null> {
  return page.evaluate(async (n) => {
    const root = await navigator.storage.getDirectory();
    try {
      const file = await (await root.getFileHandle(n)).getFile();
      const digest = await crypto.subtle.digest("SHA-256", await file.arrayBuffer());
      return [...new Uint8Array(digest)].map((b) => b.toString(16).padStart(2, "0")).join("");
    } catch {
      return null;
    }
  }, name);
}

/** Names of the entries of the page's origin-private file system. */
export async function privateEntries(page: Page): Promise<string[]> {
  return page.evaluate(async () => {
    const root = (await navigator.storage.getDirectory()) as unknown as {
      keys(): AsyncIterable<string>;
    };
    const names: string[] = [];
    for await (const name of root.keys()) names.push(name);
    return names;
  });
}
