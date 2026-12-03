import * as allure from "allure-js-commons";
import { BASE_URL } from "../../helpers/artifacts";
import { readiness, startStorage, stopStorage } from "../../helpers/control";
import {
  CHUNK,
  FAKE_PICKER,
  FileApi,
  chunkFiles,
  dropFiles,
  fileContent,
  fileRows,
  privateFileHash,
  randomChunk,
  receivedIndices,
  sha256,
} from "../../helpers/files";
import { apiOwner, browserOwner } from "../../helpers/vaults";
import { expect, test } from "../../fixtures/test";
import { VaultPage } from "../../pages/VaultPage";

// Files while the chunk storage is down (temp/s3-storage/plan.md section 3): the storage service is
// really stopped and started again through the host-side control loop (helpers/control.ts). Every
// instance shares that one bucket, so these scenarios run in the `resilience` project — after every
// other project, alone, one at a time — and always start the storage again, even on failure.

async function withStorageStopped<T>(during: () => Promise<T>): Promise<T> {
  await stopStorage();
  try {
    return await during();
  } finally {
    await startStorage();
  }
}

test.describe("Files — chunk storage outage @api", () => {
  test.beforeEach(async () => {
    await allure.epic("Scenarios");
    await allure.feature("Files");
  });

  test("15 While the file storage is down a chunk is refused with “storage unavailable” and nothing is recorded, a download is refused too; once it is back the same chunk is accepted, the file completes and its bytes are exact", async ({
    browser,
    newApi,
  }) => {
    test.setTimeout(180_000);
    const owner = await apiOwner(browser, newApi);
    const files = new FileApi(owner);
    const vault = await owner.createVault();
    const size = CHUNK + 300;
    const chunks = [0, 1].map((i) => randomChunk(size, i));
    const ready = await files.createOk(vault.id, 500);
    const readyChunk = randomChunk(500, 0);
    expect((await files.put(vault.id, ready, 0, readyChunk)).status).toBe(200);
    expect((await files.complete(vault.id, ready)).status()).toBe(200);
    const item = await files.createOk(vault.id, size);
    expect((await files.put(vault.id, item, 0, chunks[0])).status).toBe(200);

    await withStorageStopped(async () => {
      await test.step("The next chunk gets 503 STORAGE_UNAVAILABLE with a retry hint; the server records nothing", async () => {
        const response = await fetch(
          `${BASE_URL}/api/v1/vaults/${vault.id}/items/${item}/chunks/1`,
          {
            method: "PUT",
            headers: {
              Cookie: owner.cookie,
              "X-Zara-Csrf": "1",
              "Content-Type": "application/octet-stream",
            },
            body: new Uint8Array(chunks[1]),
          },
        );
        expect(response.status).toBe(503);
        expect(response.headers.get("retry-after")).toBe("5");
        expect(((await response.json()) as { code: string }).code).toBe("STORAGE_UNAVAILABLE");
        const [row] = (await fileRows(vault.id)).filter((r) => r.id === item);
        expect(receivedIndices(row.chunks_received, row.chunk_count)).toEqual([0]);
      });
      await test.step("Completing is refused, and so is downloading a complete file; the instance says it is not ready", async () => {
        expect((await files.complete(vault.id, item)).status()).not.toBe(200);
        const download = await files.chunk(vault.id, ready, 0);
        expect(download.status).toBe(503);
        expect(await readiness("api")).toBe(503);
      });
    });

    await test.step("Storage back: the same chunk is accepted, the file completes, both files read back exactly", async () => {
      expect((await files.put(vault.id, item, 1, chunks[1])).status).toBe(200);
      expect((await files.complete(vault.id, item)).status()).toBe(200);
      expect(await chunkFiles(vault.id, item)).toEqual(["0", "1"]);
      for (const [index, body] of chunks.entries()) {
        const got = await files.chunk(vault.id, item, index);
        expect(got.status).toBe(200);
        expect(got.body.equals(body)).toBe(true);
      }
      const again = await files.chunk(vault.id, ready, 0);
      expect(again.status).toBe(200);
      expect(again.body.equals(readyChunk)).toBe(true);
    });
  });
});

test.describe("Files — chunk storage outage @ui", () => {
  test.beforeEach(async () => {
    await allure.epic("Scenarios");
    await allure.feature("Files");
  });

  test("16 An upload started while the file storage is down shows “Retrying”, then stops with “File storage is unavailable right now”; once storage is back, Retry finishes it and the owner downloads the exact bytes", async ({
    page,
    browser,
    newApi,
    snap,
  }) => {
    test.setTimeout(240_000);
    await browserOwner(page, browser, newApi);
    const vaults = new VaultPage(page);
    const serverId = await vaults.create();
    await expect(vaults.dropArea).toBeVisible();
    await page.addInitScript(FAKE_PICKER);
    await page.reload();
    await expect(vaults.dropArea).toBeVisible();
    const spec = {
      name: "outage.bin",
      size: CHUNK + 4321,
      marker: "outage",
      lastModified: 1_700_000_456_000,
    };

    await withStorageStopped(async () => {
      await test.step("Dropped while storage is down: the row shows Retrying, then the upload stops with the storage message", async () => {
        await dropFiles(page, vaults.dropArea, [spec]);
        const status = vaults.fileRow(spec.name).getByTestId("upload-status");
        await expect(status).toHaveText("Connection lost. Retrying…", { timeout: 30_000 });
        await snap("retrying");
        await expect(status).toHaveText("Upload stopped.", { timeout: 60_000 });
        await expect(vaults.filesMessage).toHaveText(
          "File storage is unavailable right now. Try again in a moment.",
        );
        await snap("stopped");
        const [row] = await fileRows(serverId);
        expect(receivedIndices(row.chunks_received, row.chunk_count)).toEqual([]);
      });
    });

    await test.step("Storage back: Retry sends the file and it becomes downloadable", async () => {
      await page.getByRole("button", { name: `Retry uploading ${spec.name}` }).click();
      await expect(vaults.fileRow(spec.name)).toHaveAttribute("data-state", "ready", {
        timeout: 60_000,
      });
      await snap("finished");
    });

    await test.step("The owner downloads it; the bytes are the original", async () => {
      await page.getByRole("button", { name: `Download ${spec.name}` }).click();
      await expect(vaults.filesMessage).toHaveText(`${spec.name} downloaded.`, { timeout: 60_000 });
      expect(await privateFileHash(page, `picked-${spec.name}`)).toBe(
        sha256(fileContent(spec.size, spec.marker)),
      );
    });
  });
});
