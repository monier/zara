// @vitest-environment node
import { describe, expect, it } from "vitest";
import { createFileManifest, encryptFileChunks, type FileManifest } from "./crypto";
import {
  DecryptionError,
  DownloadCancelled,
  DownloadUnsupported,
  MEMORY_LIMIT,
  downloadFile,
  removePrivateEntry,
  strategiesFor,
  type SaveEnvironment,
} from "./fileDownload";

const CHUNK = 1024;

async function sample(size: number) {
  const plaintext = Uint8Array.from({ length: size }, (_, i) => (i * 7 + 3) & 255);
  const { manifest, fileKey } = await createFileManifest(
    { name: "notes.txt", type: "text/plain", size },
    CHUNK,
  );
  const chunks: Uint8Array[] = [];
  for await (const c of encryptFileChunks(new Blob([plaintext]), fileKey, "item-1", manifest))
    chunks.push(c.ciphertext);
  return { plaintext, manifest, fileKey, chunks };
}

/** An in-memory stand-in for a file handle and its writable stream. */
class FakeFile {
  data: number[] = [];
  pending: number[] = [];
  removed = false;
  async createWritable() {
    this.pending = [];
    return {
      write: async (d: Uint8Array) => void this.pending.push(...d),
      close: async () => {
        this.data = this.pending;
      },
      abort: async () => {
        this.pending = [];
      },
    };
  }
  async getFile() {
    return new File([Uint8Array.from(this.data)], "f");
  }
  async remove() {
    this.removed = true;
  }
}

class FakeDirectory {
  entries = new Map<string, FakeFile>();
  async getFileHandle(name: string) {
    let f = this.entries.get(name);
    if (!f) {
      f = new FakeFile();
      this.entries.set(name, f);
    }
    return f;
  }
  async removeEntry(name: string) {
    this.entries.delete(name);
  }
  async *keys() {
    yield* [...this.entries.keys()];
  }
}

function environment(kinds: ("picker" | "private")[]) {
  const saved: { blob: Blob; name: string }[] = [];
  const picked = new FakeFile();
  const directory = new FakeDirectory();
  const env: SaveEnvironment = {
    showSaveFilePicker: kinds.includes("picker") ? async () => picked : undefined,
    privateDirectory: kinds.includes("private") ? async () => directory : undefined,
    save: (blob, name) => void saved.push({ blob, name }),
  };
  return { env, saved, picked, directory };
}

function options(
  s: Awaited<ReturnType<typeof sample>>,
  env: SaveEnvironment,
  chunks = s.chunks,
  signal = new AbortController().signal,
) {
  return {
    manifest: s.manifest,
    fileKey: s.fileKey,
    itemId: "item-1",
    fetchChunk: async (i: number) => chunks[i],
    signal,
    env,
  };
}

describe("strategies", () => {
  it("prefers the picker, then the private file system, then memory below 256 MiB", () => {
    const { env } = environment(["picker", "private"]);
    expect(strategiesFor(10, env)).toEqual(["picker", "private", "memory"]);
    expect(strategiesFor(2 * 1024 ** 3, env)).toEqual(["picker", "private"]);
    const none = environment([]).env;
    expect(strategiesFor(MEMORY_LIMIT - 1, none)).toEqual(["memory"]);
    expect(strategiesFor(MEMORY_LIMIT, none)).toEqual([]);
  });

  it("refuses up front when nothing can hold a large file", async () => {
    const s = await sample(10);
    const big: FileManifest = { ...s.manifest, size: 2 * 1024 ** 3 };
    await expect(
      downloadFile({ ...options(s, environment([]).env), manifest: big }),
    ).rejects.toBeInstanceOf(DownloadUnsupported);
  });
});

describe("downloadFile", () => {
  it("writes straight to the picked file", async () => {
    const s = await sample(3000);
    const { env, picked, saved } = environment(["picker", "private"]);
    const progress: number[] = [];
    await expect(
      downloadFile({ ...options(s, env), onProgress: (d) => progress.push(d) }),
    ).resolves.toBe("picker");
    expect(Uint8Array.from(picked.data)).toEqual(s.plaintext);
    expect(saved).toHaveLength(0);
    expect(progress.at(-1)).toBe(3);
  });

  it("falls back to a private temporary file, then a download of it", async () => {
    const s = await sample(3000);
    const { env, saved, directory } = environment(["private"]);
    await expect(downloadFile(options(s, env))).resolves.toBe("private");
    expect(saved).toHaveLength(1);
    expect(saved[0].name).toBe("notes.txt");
    expect(new Uint8Array(await saved[0].blob.arrayBuffer())).toEqual(s.plaintext);
    expect([...directory.entries.keys()].every((k) => k.startsWith("zara-download-"))).toBe(true);
  });

  it("keeps a small file in memory when nothing else exists", async () => {
    const s = await sample(10);
    const { env, saved } = environment([]);
    await expect(downloadFile(options(s, env))).resolves.toBe("memory");
    expect(new Uint8Array(await saved[0].blob.arrayBuffer())).toEqual(s.plaintext);
    expect(saved[0].blob.type).toBe("application/octet-stream");
  });

  it("refuses an altered, a swapped or a missing chunk and saves nothing", async () => {
    const s = await sample(3000);
    const altered = s.chunks.map((c) => Uint8Array.from(c));
    altered[1][5] ^= 1;
    const swapped = [s.chunks[1], s.chunks[0], s.chunks[2]];
    const other = await sample(3000);
    const foreign = [s.chunks[0], other.chunks[1], s.chunks[2]];
    for (const chunks of [altered, swapped, foreign]) {
      for (const kind of ["picker", "private", "memory"] as const) {
        const { env, saved, picked, directory } = environment(kind === "memory" ? [] : [kind]);
        await expect(downloadFile(options(s, env, chunks))).rejects.toBeInstanceOf(DecryptionError);
        expect(saved).toHaveLength(0);
        expect(picked.data).toHaveLength(0);
        if (kind === "picker") expect(picked.removed).toBe(true);
        expect(directory.entries.size).toBe(0);
      }
    }
  });

  it("creates no temporary file at all when the first chunk is refused", async () => {
    const s = await sample(3000);
    const { env, directory } = environment(["private"]);
    const opened: string[] = [];
    const getFileHandle = directory.getFileHandle.bind(directory);
    directory.getFileHandle = async (name: string) => {
      opened.push(name);
      return getFileHandle(name);
    };
    const swapped = [s.chunks[1], s.chunks[0], s.chunks[2]];
    await expect(downloadFile(options(s, env, swapped))).rejects.toBeInstanceOf(DecryptionError);
    expect(opened.filter((name) => name !== "zara-download-probe")).toEqual([]);
  });

  it("can be cancelled and leaves no temporary file", async () => {
    const s = await sample(3000);
    const { env, saved, directory } = environment(["private"]);
    const controller = new AbortController();
    const chunks = s.chunks;
    await expect(
      downloadFile({
        ...options(s, env, chunks, controller.signal),
        fetchChunk: async (i) => {
          if (i === 1) controller.abort();
          return chunks[i];
        },
      }),
    ).rejects.toBeInstanceOf(DownloadCancelled);
    expect(saved).toHaveLength(0);
    expect(directory.entries.size).toBe(0);
  });
});

describe("removePrivateEntry", () => {
  it("retries while the browser still holds the file, then removes it", async () => {
    const entries = new Set(["zara-download-x"]);
    let refusals = 2;
    const root = {
      removeEntry: async (name: string) => {
        if (refusals-- > 0) throw new DOMException("busy", "NoModificationAllowedError");
        entries.delete(name);
      },
    } as unknown as Parameters<typeof removePrivateEntry>[0];
    await removePrivateEntry(root, "zara-download-x");
    expect(entries.size).toBe(0);
  });

  it("stops at once when the entry is already gone", async () => {
    let calls = 0;
    const root = {
      removeEntry: async () => {
        calls += 1;
        throw new DOMException("gone", "NotFoundError");
      },
    } as unknown as Parameters<typeof removePrivateEntry>[0];
    await removePrivateEntry(root, "zara-download-y");
    expect(calls).toBe(1);
  });
});
