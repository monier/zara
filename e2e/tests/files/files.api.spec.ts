import * as allure from "allure-js-commons";
import { adminApi } from "../../helpers/admin";
import {
  CHUNK,
  FileApi,
  chunkFiles,
  fileRows,
  randomChunk,
  vaultHasChunks,
  viewerChunk,
} from "../../helpers/files";
import { ApiViewer, b64url, openSse, openViewerStream } from "../../helpers/sharing";
import { apiOwner } from "../../helpers/vaults";
import { expect, test } from "../../fixtures/test";

// @api: the server's file rules (plan section 3.4) — chunked uploads whose state lives in the
// database and in the shared bucket (so another instance resumes them), exact chunk lengths,
// limits before any byte, completion, live events, who may read which chunk, and chunks deleted
// with their item, vault and account. Ciphertext here is random bytes of the right lengths.

const PEER_URL = process.env.E2E_PEER_URL ?? "http://api-peer:8080";

async function ownerWithVault(
  browser: Parameters<typeof apiOwner>[0],
  newApi: Parameters<typeof apiOwner>[1],
) {
  const owner = await apiOwner(browser, newApi);
  const tag = b64url(16);
  const verifier = b64url(32);
  const vault = await owner.createVault({ tag, verifier });
  return { owner, files: new FileApi(owner), vault, tag, verifier };
}

async function unlockedViewer(
  newApi: Parameters<typeof apiOwner>[1],
  tag: string,
  verifier: string,
) {
  const viewer = await ApiViewer.create(newApi, tag);
  await viewer.greet();
  expect((await viewer.unlock(verifier)).status()).toBe(200);
  return viewer;
}

const cookieOf = (viewer: ApiViewer) =>
  [viewer.viewerCookie, viewer.sessionCookie].filter(Boolean).join("; ");

test.describe("Files — server rules @api", () => {
  test.beforeEach(async () => {
    await allure.epic("Scenarios");
    await allure.feature("Files");
  });

  test("08 An upload interrupted by an instance restart finishes on another instance, sending only the missing chunks; the viewer reads the exact bytes", async ({
    browser,
    newApi,
  }) => {
    const { files, vault, tag, verifier } = await ownerWithVault(browser, newApi);
    const size = 2 * CHUNK + 50;
    const chunks = [0, 1, 2].map((i) => randomChunk(size, i));
    const itemId = await files.createOk(vault.id, size);

    await test.step("Chunk 0 reaches the first instance", async () => {
      expect((await files.put(vault.id, itemId, 0, chunks[0])).status).toBe(200);
    });
    await test.step("Another instance (a restarted process) knows what was received", async () => {
      const response = await files.upload(vault.id, itemId, PEER_URL);
      expect(response.status()).toBe(200);
      expect((await response.json()).data.upload).toEqual({
        itemId,
        state: "uploading",
        chunkCount: 3,
        received: [0],
      });
    });
    await test.step("The missing chunks and the completion go to the other instance", async () => {
      for (const i of [1, 2])
        expect((await files.put(vault.id, itemId, i, chunks[i], PEER_URL)).status).toBe(200);
      const done = await files.complete(vault.id, itemId, PEER_URL);
      expect(done.status(), await done.text()).toBe(200);
      expect((await done.json()).data.item).toMatchObject({
        state: "ready",
        chunkCount: 3,
        chunksReceived: 3,
      });
    });
    await test.step("A viewer reads every chunk, byte for byte, from the first instance", async () => {
      const viewer = await unlockedViewer(newApi, tag, verifier);
      for (const i of [0, 1, 2]) {
        const got = await viewerChunk(tag, itemId, i, cookieOf(viewer));
        expect(got.status).toBe(200);
        expect(got.body.equals(chunks[i])).toBe(true);
      }
      expect((await viewerChunk(tag, itemId, 3, cookieOf(viewer))).status).toBe(404);
    });
  });

  test("09 Chunk lengths, layout and completion are checked; a file over 2 GiB is refused before any byte, 2 GiB itself is accepted", async ({
    browser,
    newApi,
  }) => {
    const { files, vault } = await ownerWithVault(browser, newApi);
    const size = CHUNK + 10;
    const itemId = await files.createOk(vault.id, size);

    const short = await files.put(vault.id, itemId, 0, randomChunk(size, 0).subarray(1));
    expect(short.status).toBe(422);
    expect(short.body.code).toBe("CHUNK_SIZE");
    expect((await files.put(vault.id, itemId, 2, randomChunk(size, 1))).status).toBe(404);

    const early = await files.complete(vault.id, itemId);
    expect(early.status()).toBe(409);
    expect((await early.json()).code).toBe("UPLOAD_INCOMPLETE");
    for (const i of [0, 1])
      expect((await files.put(vault.id, itemId, i, randomChunk(size, i))).status).toBe(200);
    expect((await files.complete(vault.id, itemId)).status()).toBe(200);
    const late = await files.put(vault.id, itemId, 0, randomChunk(size, 0));
    expect(late.status).toBe(409);
    expect(late.body.code).toBe("UPLOAD_FINISHED");

    const layout = await files.create(vault.id, 10, { chunkCount: 2 });
    expect(layout.response.status()).toBe(422);
    expect((await layout.response.json()).code).toBe("FILE_LAYOUT");

    const tooLarge = await files.create(vault.id, 2 * 1024 ** 3 + 1);
    expect(tooLarge.response.status()).toBe(422);
    expect(await tooLarge.response.json()).toMatchObject({
      code: "FILE_TOO_LARGE",
      data: { limit: 2 * 1024 ** 3 },
    });
    // 2 GiB is accepted as declared (512 chunks), with no byte sent; then removed.
    const max = await files.createOk(vault.id, 2 * 1024 ** 3);
    expect((await fileRows(vault.id)).find((r) => r.id === max)?.chunk_count).toBe(512);
    expect(
      (await files.owner.call("DELETE", `/api/v1/vaults/${vault.id}/items/${max}`)).status(),
    ).toBe(200);
  });

  test("10 Live: the viewer stream announces a new file, its progress without moving seq, its completion and its removal; the chunks go with it", async ({
    browser,
    newApi,
  }) => {
    const { files, vault, tag, verifier } = await ownerWithVault(browser, newApi);
    const viewer = await unlockedViewer(newApi, tag, verifier);
    const stream = await openViewerStream(PEER_URL, viewer);
    try {
      expect(stream.status).toBe(200);
      const size = CHUNK + 1;
      const itemId = await files.createOk(vault.id, size);
      const created = await stream.waitFor(
        (e) => e.event === "item.upserted" && e.data.itemId === itemId,
      );
      expect(created).toBeTruthy();
      expect((await files.put(vault.id, itemId, 1, randomChunk(size, 1))).status).toBe(200);
      const progress = await stream.waitFor((e) => e.event === "file.progress");
      expect(progress?.data).toMatchObject({
        itemId,
        seq: created?.data.seq,
        progress: { received: 1, chunkCount: 2 },
      });
      expect(Object.keys(progress?.data ?? {}).sort()).toEqual([
        "itemId",
        "progress",
        "seq",
        "type",
        "vaultId",
      ]);

      expect((await files.put(vault.id, itemId, 0, randomChunk(size, 0))).status).toBe(200);
      expect((await files.complete(vault.id, itemId)).status()).toBe(200);
      const ready = await stream.waitFor(
        (e) =>
          e.event === "item.upserted" &&
          e.data.itemId === itemId &&
          Number(e.data.seq) === Number(created?.data.seq) + 1,
      );
      expect(ready, "completion moves seq by one").toBeTruthy();

      expect(await chunkFiles(vault.id, itemId)).toEqual(["0", "1"]);
      expect(
        (await files.owner.call("DELETE", `/api/v1/vaults/${vault.id}/items/${itemId}`)).status(),
      ).toBe(200);
      expect(
        await stream.waitFor((e) => e.event === "item.deleted" && e.data.itemId === itemId),
      ).toBeTruthy();
      expect(await chunkFiles(vault.id, itemId)).toEqual([]);
    } finally {
      await stream.close();
    }
  });

  test("11 A viewer session reads only its own vault's complete files and can upload nothing; another owner gets 404", async ({
    browser,
    newApi,
  }) => {
    const a = await ownerWithVault(browser, newApi);
    const b = await ownerWithVault(browser, newApi);
    const size = 100;
    const mine = await a.files.createOk(a.vault.id, size);
    const theirs = await b.files.createOk(b.vault.id, size);
    for (const [f, v, id] of [
      [a.files, a.vault.id, mine],
      [b.files, b.vault.id, theirs],
    ] as const) {
      expect((await f.put(v, id, 0, randomChunk(size, 0))).status).toBe(200);
    }
    const viewer = await unlockedViewer(newApi, a.tag, a.verifier);
    const cookie = cookieOf(viewer);

    expect((await viewerChunk(a.tag, mine, 0, cookie)).status, "not before completion").toBe(404);
    // The owner reads a recorded chunk of the unfinished file (resume verification).
    expect((await a.files.chunk(a.vault.id, mine, 0)).status).toBe(200);
    expect((await a.files.complete(a.vault.id, mine)).status()).toBe(200);
    expect((await b.files.complete(b.vault.id, theirs)).status()).toBe(200);
    expect((await viewerChunk(a.tag, mine, 0, cookie)).status).toBe(200);
    expect((await viewerChunk(a.tag, theirs, 0, cookie)).status, "another vault's file").toBe(404);
    expect((await viewerChunk(b.tag, theirs, 0, cookie)).status, "another vault's tag").toBe(401);

    // Uploads with a viewer session: no write route on the share side, and the owner routes refuse it.
    const share = await viewer.api.fetch(`/api/v1/share/${a.tag}/items/${mine}/chunks/0`, {
      method: "PUT",
      headers: { Cookie: cookie, "X-Zara-Csrf": "1" },
      data: randomChunk(size, 0),
    });
    expect(share.status()).toBe(405);
    const owner = await viewer.api.fetch(`/api/v1/vaults/${a.vault.id}/items/${mine}/chunks/0`, {
      method: "PUT",
      headers: { Cookie: cookie, "X-Zara-Csrf": "1" },
      data: randomChunk(size, 0),
    });
    expect(owner.status()).toBe(401);
    const create = await viewer.api.post(`/api/v1/vaults/${a.vault.id}/items`, {
      headers: { Cookie: cookie, "X-Zara-Csrf": "1" },
      data: {
        id: crypto.randomUUID(),
        type: "file",
        encPayload: b64url(120),
        size: 1,
        chunkCount: 1,
      },
    });
    expect(create.status()).toBe(401);

    // Another owner sees nothing of A's files.
    expect((await b.files.chunk(a.vault.id, mine, 0)).status).toBe(404);
    expect((await b.files.upload(a.vault.id, mine)).status()).toBe(404);
  });

  test("12 Deleting a vault, and deleting an account, remove their chunks from storage", async ({
    browser,
    newApi,
  }) => {
    const first = await ownerWithVault(browser, newApi);
    const id = await first.files.createOk(first.vault.id, 10);
    expect((await first.files.put(first.vault.id, id, 0, randomChunk(10, 0))).status).toBe(200);
    expect(await vaultHasChunks(first.vault.id)).toBe(true);
    expect((await first.owner.call("DELETE", `/api/v1/vaults/${first.vault.id}`)).status()).toBe(
      200,
    );
    expect(await vaultHasChunks(first.vault.id)).toBe(false);

    const second = await ownerWithVault(browser, newApi);
    const other = await second.files.createOk(second.vault.id, 10);
    expect((await second.files.put(second.vault.id, other, 0, randomChunk(10, 0))).status).toBe(
      200,
    );
    const admin = await adminApi(browser, await newApi());
    const user = await admin.user(second.owner.email);
    const removed = await admin.call("DELETE", `/api/v1/admin/users/${user.id}`);
    expect(removed.status()).toBe(200);
    expect(await vaultHasChunks(second.vault.id)).toBe(false);
    // The account's session went with it.
    const stream = await openSse(
      PEER_URL,
      `/api/v1/vaults/${second.vault.id}/events`,
      second.owner.cookie,
    );
    expect(stream.status).toBe(401);
    await stream.close();
  });
});
