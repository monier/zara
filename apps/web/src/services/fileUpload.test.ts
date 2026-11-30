// @vitest-environment node
import { describe, expect, it } from "vitest";
import { ApiError } from "./api/client";
import type { VaultItem } from "./api/vaults";
import {
  createFileManifest,
  decryptFileChunks,
  encryptFileChunk,
  fromBase64Url,
  sha256OfBlob,
} from "./crypto";
import {
  createEncryptor,
  isRetryable,
  matchesUnfinished,
  resumeOrRestart,
  runUpload,
  verificationSample,
  verifySameFile,
  type ResumeOptions,
} from "./fileUpload";

const noSleep = () => Promise.resolve();

describe("runUpload", () => {
  it("sends every missing chunk with at most three in flight and three sealed chunks alive", async () => {
    // A 2 GiB file has 512 chunks: simulate them without any real buffer of that size.
    const missing = Array.from({ length: 512 }, (_, i) => i);
    let inFlight = 0;
    let maxInFlight = 0;
    let alive = 0;
    let maxAlive = 0;
    const sent: number[] = [];
    await runUpload({
      missing,
      signal: new AbortController().signal,
      encrypt: async () => {
        alive += 1;
        maxAlive = Math.max(maxAlive, alive);
        return new Uint8Array(16);
      },
      send: async (index) => {
        inFlight += 1;
        maxInFlight = Math.max(maxInFlight, inFlight);
        await new Promise((r) => setTimeout(r, 0));
        inFlight -= 1;
        alive -= 1;
        sent.push(index);
      },
      sleep: noSleep,
    });
    expect(sent.sort((a, b) => a - b)).toEqual(missing);
    expect(maxInFlight).toBe(3);
    expect(maxAlive).toBeLessThanOrEqual(3);
  });

  it("sends only the chunks it is given (resume)", async () => {
    const sent: number[] = [];
    await runUpload({
      missing: [1, 4],
      signal: new AbortController().signal,
      encrypt: async () => new Uint8Array(1),
      send: async (i) => void sent.push(i),
    });
    expect(sent.sort()).toEqual([1, 4]);
  });

  it("retries a network failure with exponential backoff, sealing the chunk once", async () => {
    const waits: number[] = [];
    let sealed = 0;
    let tries = 0;
    let retries = 0;
    await runUpload({
      missing: [0],
      signal: new AbortController().signal,
      encrypt: async () => {
        sealed += 1;
        return new Uint8Array(1);
      },
      send: async () => {
        tries += 1;
        if (tries < 4) throw new ApiError(0, "NETWORK_ERROR", "down");
      },
      onRetry: () => (retries += 1),
      sleep: async (ms) => void waits.push(ms),
    });
    expect(tries).toBe(4);
    expect(sealed).toBe(1);
    expect(retries).toBe(3);
    expect(waits).toEqual([500, 1000, 2000]);
  });

  it("stops at once on a refusal (a limit) and after the last attempt", async () => {
    const limit = new ApiError(422, "VAULT_TOO_LARGE", "full", { limit: 1 });
    let sends = 0;
    await expect(
      runUpload({
        missing: [0, 1, 2, 3, 4, 5],
        signal: new AbortController().signal,
        encrypt: async () => new Uint8Array(1),
        send: async () => {
          sends += 1;
          throw limit;
        },
        sleep: noSleep,
      }),
    ).rejects.toBe(limit);
    expect(sends).toBeLessThanOrEqual(3);

    await expect(
      runUpload({
        missing: [0],
        signal: new AbortController().signal,
        encrypt: async () => new Uint8Array(1),
        send: async () => {
          throw new ApiError(503, "SERVICE_UNAVAILABLE", "restarting");
        },
        attempts: 3,
        sleep: noSleep,
      }),
    ).rejects.toMatchObject({ status: 503 });
  });

  it("stops when cancelled (the file was removed)", async () => {
    const controller = new AbortController();
    const sent: number[] = [];
    await expect(
      runUpload({
        missing: [0, 1, 2, 3, 4, 5, 6],
        signal: controller.signal,
        concurrency: 1,
        encrypt: async () => new Uint8Array(1),
        send: async (i) => {
          sent.push(i);
          if (i === 1) controller.abort();
        },
      }),
    ).rejects.toThrow();
    expect(sent).toEqual([0, 1]);
  });

  it("classifies failures", () => {
    expect(isRetryable(new ApiError(0, "NETWORK_ERROR", ""))).toBe(true);
    expect(isRetryable(new ApiError(502, "X", ""))).toBe(true);
    expect(isRetryable(new ApiError(429, "X", ""))).toBe(true);
    expect(isRetryable(new ApiError(422, "CHUNK_SIZE", ""))).toBe(false);
    expect(isRetryable(new ApiError(404, "NOT_FOUND", ""))).toBe(false);
  });
});

describe("resume matching and in-place encryption", () => {
  it("matches an unfinished upload by name, size and modification time only", async () => {
    const { manifest } = await createFileManifest({
      name: "report.pdf",
      type: "application/pdf",
      size: 10,
      lastModified: 1_700_000_000_000,
    });
    const file = { name: "report.pdf", size: 10, lastModified: 1_700_000_000_000 };
    expect(matchesUnfinished(file, manifest)).toBe(true);
    expect(matchesUnfinished({ ...file, size: 11 }, manifest)).toBe(false);
    expect(matchesUnfinished({ ...file, lastModified: 1 }, manifest)).toBe(false);
    expect(matchesUnfinished({ ...file, name: "other.pdf" }, manifest)).toBe(false);
  });

  it("seals chunks that decrypt back to the file (no Worker in Node: in place)", async () => {
    const bytes = Uint8Array.from({ length: 2500 }, (_, i) => i & 255);
    const file = new Blob([bytes]);
    const { manifest, fileKey } = await createFileManifest(
      { name: "a.bin", type: "", size: bytes.length },
      1024,
    );
    const encryptor = createEncryptor(file, fileKey, "item-1", manifest);
    const chunks = [];
    for (let i = 0; i < manifest.chunkCount; i++) chunks.push(await encryptor.encrypt(i));
    encryptor.close();
    const out: number[] = [];
    for await (const plain of decryptFileChunks(chunks, fileKey, "item-1", manifest))
      out.push(...plain);
    expect(Uint8Array.from(out)).toEqual(bytes);
  });
});

describe("resume only from the same file", () => {
  const CHUNK = 1024;
  const SIZE = 5 * CHUNK + 300; // 6 chunks
  const lastModified = 1_700_000_000_000;

  const content = (seed: number) =>
    Uint8Array.from({ length: SIZE }, (_, i) => (i * 31 + seed) & 255);

  /** A partly uploaded file as the server holds it: manifest, FK and the stored ciphertext. */
  async function partlyUploaded(received: number[]) {
    const original = content(7);
    const { manifest, fileKey } = await createFileManifest(
      { name: "report.pdf", type: "application/pdf", size: SIZE, lastModified },
      CHUNK,
    );
    const stored = new Map<number, Uint8Array>();
    for (const index of received) {
      stored.set(
        index,
        (await encryptFileChunk(new Blob([original]), fileKey, "item-1", manifest, index))
          .ciphertext,
      );
    }
    const calls = { deleted: [] as string[], started: 0, newKeys: [] as CryptoKey[] };
    const api = {
      getUpload: async () => ({
        upload: { itemId: "item-1", state: "uploading" as const, chunkCount: 6, received },
      }),
      getOwnerChunk: async (_v: string, _i: string, index: number) => {
        const chunk = stored.get(index);
        if (!chunk) throw new Error("not stored");
        return chunk as Uint8Array<ArrayBuffer>;
      },
      deleteItem: async (_v: string, itemId: string) => {
        calls.deleted.push(itemId);
        return { seq: 9 };
      },
      startFile: async () => {
        calls.started += 1;
        const fresh = await createFileManifest({ name: "report.pdf", type: "", size: SIZE }, CHUNK);
        calls.newKeys.push(fresh.fileKey);
        return {
          item: { id: "item-2" } as VaultItem,
          seq: 10,
          manifest: fresh.manifest,
          fileKey: fresh.fileKey,
        };
      },
    };
    const decide = (bytes: Uint8Array<ArrayBuffer>, sample?: (r: number[]) => number[]) =>
      resumeOrRestart({
        serverVaultId: "v",
        vaultKey: fileKey, // unused by the injected startFile
        vaultId: "Ab3x9KqT",
        file: new File([bytes], "report.pdf", { lastModified }),
        item: { id: "item-1" } as VaultItem,
        manifest,
        fileKey,
        api: api as unknown as ResumeOptions["api"],
        sample,
      });
    return { original, manifest, fileKey, calls, decide };
  }

  it("samples the first and the last received chunk plus random others, at most four", () => {
    for (let run = 0; run < 20; run++) {
      const sample = verificationSample([9, 2, 5, 7, 3, 11, 4]);
      expect(sample).toHaveLength(4);
      expect(sample[0]).toBe(2);
      expect(sample.at(-1)).toBe(11);
      expect(new Set(sample).size).toBe(4);
    }
    expect(verificationSample([3, 1])).toEqual([1, 3]);
    expect(verificationSample([])).toEqual([]);
  });

  it("resumes the same file with the missing chunks only", async () => {
    const { original, calls, decide } = await partlyUploaded([0, 1, 3, 4]);
    const decision = await decide(original);
    expect(decision).toEqual({ kind: "resume", missing: [2, 5], received: 4 });
    expect(calls.deleted).toEqual([]);
    expect(calls.started).toBe(0);
  });

  it("refuses a different file with the same name, size and modification time, discards the upload and restarts with a new FK", async () => {
    const { manifest, fileKey, calls, decide } = await partlyUploaded([0, 1, 3, 4]);
    const other = content(99);
    expect(matchesUnfinished({ name: "report.pdf", size: SIZE, lastModified }, manifest)).toBe(
      true,
    );
    const decision = await decide(other);
    expect(decision.kind).toBe("restart");
    expect(calls.deleted).toEqual(["item-1"]);
    expect(calls.started).toBe(1);
    if (decision.kind !== "restart") throw new Error("expected a restart");
    expect(decision.started.fileKey).not.toBe(fileKey);
    expect(decision.started.manifest.FK).not.toBe(manifest.FK);
    expect(decision.discardedSeq).toBe(9);
  });

  it("refuses a file that differs in one byte inside a sampled chunk", async () => {
    const { original, calls, decide } = await partlyUploaded([0, 1, 3, 4]);
    const edited = Uint8Array.from(original);
    edited[4 * CHUNK + 17] ^= 0x01; // inside chunk 4, the last received one (always sampled)
    expect((await decide(edited)).kind).toBe("restart");
    expect(calls.deleted).toEqual(["item-1"]);

    // The same holds for a chunk drawn at random: here the sample is forced to include chunk 1.
    const again = await partlyUploaded([0, 1, 3, 4]);
    const inner = Uint8Array.from(again.original);
    inner[CHUNK + 5] ^= 0x80;
    expect((await again.decide(inner, () => [0, 1, 4])).kind).toBe("restart");
  });

  it("restarts when the server holds no recorded chunk (nothing to compare)", async () => {
    const { original, calls, decide } = await partlyUploaded([]);
    expect((await decide(original)).kind).toBe("restart");
    expect(calls.deleted).toEqual(["item-1"]);
  });

  it("verifySameFile refuses a stored chunk it cannot read", async () => {
    const { original, manifest, fileKey } = await partlyUploaded([0]);
    await expect(
      verifySameFile({
        file: new Blob([original]),
        fileKey,
        itemId: "item-1",
        manifest,
        received: [0],
        fetchChunk: async () => {
          throw new Error("gone");
        },
      }),
    ).resolves.toBe(false);
  });
});

describe("resume proven by the whole-file digest", () => {
  const oneShot = async (bytes: Uint8Array<ArrayBuffer>) =>
    new Uint8Array(await crypto.subtle.digest("SHA-256", bytes));
  const CHUNK = 1024;
  const SIZE = 5 * CHUNK + 300; // 6 chunks
  const lastModified = 1_700_000_000_000;
  const content = (seed: number) =>
    Uint8Array.from({ length: SIZE }, (_, i) => (i * 31 + seed) & 255);

  async function partlyUploaded(received: number[], withDigest: boolean) {
    const original = content(7);
    const { manifest, fileKey } = await createFileManifest(
      {
        name: "report.pdf",
        type: "application/pdf",
        size: SIZE,
        lastModified,
        ...(withDigest ? { sha256: await sha256OfBlob(new Blob([original]), CHUNK) } : {}),
      },
      CHUNK,
    );
    const stored = new Map<number, Uint8Array>();
    for (const index of received) {
      stored.set(
        index,
        (await encryptFileChunk(new Blob([original]), fileKey, "item-1", manifest, index))
          .ciphertext,
      );
    }
    const calls = { deleted: 0, started: 0 };
    const api = {
      getUpload: async () => ({
        upload: { itemId: "item-1", state: "uploading" as const, chunkCount: 6, received },
      }),
      getOwnerChunk: async (_v: string, _i: string, index: number) =>
        stored.get(index) as Uint8Array<ArrayBuffer>,
      deleteItem: async () => {
        calls.deleted += 1;
        return { seq: 9 };
      },
      startFile: async () => {
        calls.started += 1;
        const fresh = await createFileManifest({ name: "report.pdf", type: "", size: SIZE }, CHUNK);
        return { item: { id: "item-2" } as VaultItem, seq: 10, ...fresh };
      },
    };
    const decide = (bytes: Uint8Array<ArrayBuffer>, sample?: (r: number[]) => number[]) =>
      resumeOrRestart({
        serverVaultId: "v",
        vaultKey: fileKey,
        vaultId: "Ab3x9KqT",
        file: new File([bytes], "report.pdf", { lastModified }),
        item: { id: "item-1" } as VaultItem,
        manifest,
        fileKey,
        api: api as unknown as ResumeOptions["api"],
        sample,
      });
    return { original, manifest, calls, decide };
  }

  it("digests a file in slices exactly like a one-shot SHA-256", async () => {
    const bytes = content(3);
    const expected = await oneShot(bytes);
    for (const slice of [1, 7, 1024, SIZE, SIZE * 2]) {
      expect(await sha256OfBlob(new Blob([bytes]), slice)).toEqual(expected);
    }
    expect(await sha256OfBlob(new Blob([]))).toEqual(await oneShot(new Uint8Array(0)));
  });

  it("seals the digest in the manifest of a new file", async () => {
    const { manifest, original } = await partlyUploaded([], true);
    expect(fromBase64Url(manifest.sha256 ?? "")).toEqual(await oneShot(original));
  });

  it("resumes the same file, even when the server recorded no chunk yet", async () => {
    const some = await partlyUploaded([0, 1, 3, 4], true);
    expect(await some.decide(some.original)).toEqual({
      kind: "resume",
      missing: [2, 5],
      received: 4,
    });
    const none = await partlyUploaded([], true);
    expect(await none.decide(none.original)).toEqual({
      kind: "resume",
      missing: [0, 1, 2, 3, 4, 5],
      received: 0,
    });
    expect(none.calls.deleted).toBe(0);
  });

  it("refuses a file that differs only in a chunk the sample never reads — which the sampled proof alone would resume", async () => {
    const edited = (original: Uint8Array) => {
      const copy = Uint8Array.from(original);
      copy[2 * CHUNK + 9] ^= 0x01; // chunk 2: missing on the server, so never compared
      return copy;
    };
    const sampledOnly = await partlyUploaded([0, 1, 3, 4], false);
    expect((await sampledOnly.decide(edited(sampledOnly.original))).kind).toBe("resume");

    const withDigest = await partlyUploaded([0, 1, 3, 4], true);
    const decision = await withDigest.decide(edited(withDigest.original));
    expect(decision.kind).toBe("restart");
    expect(withDigest.calls.deleted).toBe(1);
    expect(withDigest.calls.started).toBe(1);
  });

  it("refuses a manifest digest that is not 32 bytes", async () => {
    await expect(
      createFileManifest({ name: "a", type: "", size: 1, sha256: new Uint8Array(31) }),
    ).rejects.toThrow(RangeError);
  });
});
