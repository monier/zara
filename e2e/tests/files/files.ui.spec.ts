import { readFile } from "node:fs/promises";
import type { APIRequestContext, Browser, Download, Locator, Page } from "@playwright/test";
import * as allure from "allure-js-commons";
import { newActor } from "../../helpers/admin";
import { columnsContaining, query } from "../../helpers/db";
import {
  CHUNK,
  FAKE_PICKER,
  WITHOUT_PICKER,
  chunkFiles,
  dropFiles,
  fileContent,
  fileRows,
  privateEntries,
  privateFileHash,
  receivedIndices,
  sha256,
  storedBytes,
  swapChunks,
  tamperChunk,
} from "../../helpers/files";
import { browserOwner } from "../../helpers/vaults";
import { expect, snapPage, test } from "../../fixtures/test";
import { VaultPage } from "../../pages/VaultPage";
import { ViewerPage } from "../../pages/ViewerPage";

// Files through the screens (plan section 3.4): the owner uploads through the picker or by
// dropping, the viewer already on the page sees each file appear live and downloads it at once;
// the bytes equal the originals. Resume after a reload sends only the missing chunks; the save
// picker, the private-file fallback, removal, tampering in storage, storage outages, keyboard use and accessibility.
// Test files are small, plus multi-chunk files of three 4 MiB chunks.

type NewApi = (o?: { clientAddress?: string; baseURL?: string }) => Promise<APIRequestContext>;

interface Shared {
  vaults: VaultPage;
  serverId: string;
  link: string;
  password: string;
}

async function ownerWithVault(page: Page, browser: Browser, newApi: NewApi): Promise<Shared> {
  await browserOwner(page, browser, newApi);
  const vaults = new VaultPage(page);
  const serverId = await vaults.create();
  await expect(vaults.dropArea).toBeVisible();
  return {
    vaults,
    serverId,
    link: (await vaults.shareLink.textContent()) ?? "",
    password: (await vaults.sharePassword.textContent()) ?? "",
  };
}

/** A viewer in its own browser context, already on the open vault. */
async function viewerOn(
  browser: Browser,
  testInfo: Parameters<typeof newActor>[1],
  shared: Shared,
  script: string,
) {
  const { context, page } = await newActor(browser, testInfo, "viewer");
  await context.addInitScript(script);
  const viewer = new ViewerPage(page);
  await viewer.goto(shared.link);
  await viewer.enter(shared.password);
  await expect(viewer.live).toBeVisible({ timeout: 20_000 });
  return { context, page, viewer };
}

const file = (name: string, size: number, marker = name) => ({
  name,
  mimeType: "application/octet-stream",
  buffer: fileContent(size, marker),
});

async function savedHash(download: Download): Promise<string> {
  const filePath = await download.path();
  return sha256(await readFile(filePath));
}

/** Clicks Download and returns the browser download's hash (the private-file or memory path). */
async function downloadVia(page: Page, button: Locator): Promise<{ name: string; hash: string }> {
  const [download] = await Promise.all([page.waitForEvent("download"), button.click()]);
  return { name: download.suggestedFilename(), hash: await savedHash(download) };
}

async function tabTo(page: Page, target: Locator, max = 40): Promise<void> {
  for (let i = 0; i < max; i++) {
    if (await target.evaluate((el) => el === document.activeElement)) return;
    await page.keyboard.press("Tab");
  }
  throw new Error("target never received focus with Tab");
}

test.describe("Files — upload, live list and download @ui", () => {
  test.beforeEach(async () => {
    await allure.epic("Scenarios");
    await allure.feature("Files");
  });

  test("01 The owner uploads two files; the viewer, already on the page, sees both appear and downloads each with the save picker; the bytes equal the originals", async ({
    page,
    browser,
    newApi,
    snap,
  }, testInfo) => {
    test.setTimeout(180_000);
    const shared = await ownerWithVault(page, browser, newApi);
    const {
      context,
      page: viewerPage,
      viewer,
    } = await viewerOn(browser, testInfo, shared, FAKE_PICKER);
    const small = file("alpha-notes.txt", 3000);
    const large = file("bravo-archive.bin", 2 * CHUNK + 1234);
    try {
      await test.step("The owner picks both files at once", async () => {
        await shared.vaults.fileInput.setInputFiles([small, large]);
        for (const f of [small, large]) {
          await expect(shared.vaults.fileRow(f.name)).toHaveAttribute("data-state", "ready", {
            timeout: 90_000,
          });
        }
        await expect(shared.vaults.fileRow(large.name)).toContainText("8.0 MB");
        await snap("owner-two-files");
      });
      await test.step("The viewer sees both, with Download, without reloading", async () => {
        for (const f of [small, large])
          await expect(viewer.download(f.name)).toBeVisible({ timeout: 20_000 });
        await snapPage(viewerPage, testInfo, 1, "viewer-two-files");
      });
      for (const f of [small, large]) {
        await test.step(`The viewer downloads ${f.name}; the saved bytes are the original`, async () => {
          await viewer.download(f.name).click();
          await expect(viewer.filesMessage).toHaveText(`${f.name} downloaded.`, {
            timeout: 60_000,
          });
          expect(await privateFileHash(viewerPage, `picked-${f.name}`)).toBe(sha256(f.buffer));
        });
      }
      const rows = await fileRows(shared.serverId);
      expect(rows.map((r) => r.state)).toEqual(["ready", "ready"]);
      expect(rows.map((r) => r.chunk_count)).toEqual([1, 3]);
    } finally {
      await context.close();
    }
  });

  test("02 A file dropped while the viewer watches shows “uploading…” then “Download”, without a reload", async ({
    page,
    browser,
    newApi,
  }, testInfo) => {
    test.setTimeout(120_000);
    const shared = await ownerWithVault(page, browser, newApi);
    const {
      context,
      page: viewerPage,
      viewer,
    } = await viewerOn(browser, testInfo, shared, WITHOUT_PICKER);
    const spec = {
      name: "charlie-live.bin",
      size: 2 * CHUNK + 10,
      marker: "charlie",
      lastModified: 1_700_000_000_000,
    };
    try {
      await viewerPage.evaluate(() => ((window as unknown as { stayed: number }).stayed = 1));
      // Slow chunks so "uploading…" is visible for a while.
      await page.route("**/items/*/chunks/*", async (route) => {
        await new Promise((r) => setTimeout(r, 1200));
        await route.continue();
      });
      await test.step("The owner drops the file", async () => {
        await dropFiles(page, shared.vaults.dropArea, [spec]);
      });
      await test.step("The viewer sees it uploading, with its progress", async () => {
        await expect(viewer.fileRow(spec.name)).toContainText("uploading…", { timeout: 20_000 });
        await expect(viewer.fileRow(spec.name)).toHaveAttribute("data-state", "uploading");
        await snapPage(viewerPage, testInfo, 1, "uploading");
      });
      await test.step("…then Download as soon as it is complete, and it downloads at once", async () => {
        await expect(viewer.download(spec.name)).toBeVisible({ timeout: 60_000 });
        const saved = await downloadVia(viewerPage, viewer.download(spec.name));
        expect(saved.name).toBe(spec.name);
        expect(saved.hash).toBe(sha256(fileContent(spec.size, spec.marker)));
        expect(
          await viewerPage.evaluate(() => (window as unknown as { stayed?: number }).stayed),
        ).toBe(1);
        await snapPage(viewerPage, testInfo, 2, "ready");
      });
    } finally {
      await context.close();
    }
  });

  test("03 An upload interrupted by a reload finishes when the same file is dropped again, sending only the missing chunks", async ({
    page,
    browser,
    newApi,
    snap,
  }) => {
    test.setTimeout(150_000);
    const shared = await ownerWithVault(page, browser, newApi);
    await page.addInitScript(FAKE_PICKER);
    const spec = {
      name: "delta-resume.bin",
      size: 2 * CHUNK + 777,
      marker: "delta",
      lastModified: 1_700_000_123_000,
    };
    await test.step("Chunks 1 and 2 cannot get through; chunk 0 arrives", async () => {
      await page.route(/\/chunks\/[12]$/, (route) => route.abort("failed"));
      await dropFiles(page, shared.vaults.dropArea, [spec]);
      await expect
        .poll(
          async () => {
            const [row] = await fileRows(shared.serverId);
            return row ? receivedIndices(row.chunks_received, row.chunk_count) : [];
          },
          { timeout: 30_000 },
        )
        .toEqual([0]);
    });
    const sent: number[] = [];
    await test.step("The owner reloads in the middle; the file shows as unfinished", async () => {
      // Reload first, while chunks 1 and 2 are still blocked: lifting the block before the reload
      // let the upload's own retry deliver them in between (a race under load).
      await page.reload();
      await page.unrouteAll({ behavior: "ignoreErrors" });
      await expect(shared.vaults.fileRow(spec.name)).toContainText("drop the same file again", {
        timeout: 20_000,
      });
      await snap("unfinished");
      page.on("request", (request) => {
        const match = /\/chunks\/(\d+)$/.exec(request.url());
        if (request.method() === "PUT" && match) sent.push(Number(match[1]));
      });
    });
    await test.step("Dropping the same file resumes it: only chunks 1 and 2 are sent", async () => {
      await dropFiles(page, shared.vaults.dropArea, [spec]);
      await expect(shared.vaults.fileRow(spec.name)).toHaveAttribute("data-state", "ready", {
        timeout: 60_000,
      });
      expect(sent.sort()).toEqual([1, 2]);
      expect(await fileRows(shared.serverId)).toHaveLength(1);
    });
    await test.step("The owner downloads it; the bytes are the original", async () => {
      await page.getByRole("button", { name: `Download ${spec.name}` }).click();
      await expect(shared.vaults.filesMessage).toHaveText(`${spec.name} downloaded.`, {
        timeout: 60_000,
      });
      expect(await privateFileHash(page, `picked-${spec.name}`)).toBe(
        sha256(fileContent(spec.size, spec.marker)),
      );
    });
  });

  test("14 A different file with the same name, size and modification time is not resumed: the unfinished upload is discarded and the file uploads from the start with a new key", async ({
    page,
    browser,
    newApi,
    snap,
  }) => {
    test.setTimeout(150_000);
    const shared = await ownerWithVault(page, browser, newApi);
    await page.addInitScript(FAKE_PICKER);
    const first = {
      name: "kilo-lookalike.bin",
      size: 2 * CHUNK + 333,
      marker: "kilo-original",
      lastModified: 1_700_000_456_000,
    };
    const lookalike = { ...first, marker: "kilo-impostor" };
    let original: { id: string; manifest: Buffer };
    await test.step("An upload stops after chunk 0; the owner reloads", async () => {
      await page.route(/\/chunks\/[12]$/, (route) => route.abort("failed"));
      await dropFiles(page, shared.vaults.dropArea, [first]);
      await expect
        .poll(
          async () => {
            const [row] = await fileRows(shared.serverId);
            return row ? receivedIndices(row.chunks_received, row.chunk_count) : [];
          },
          { timeout: 30_000 },
        )
        .toEqual([0]);
      const [row] = await query<{ id: string; enc_payload: Buffer }>(
        "SELECT id, enc_payload FROM vault_items WHERE vault_id = $1 AND type = 'file'",
        [shared.serverId],
      );
      original = { id: row.id, manifest: row.enc_payload };
      // Reload first, while chunks 1 and 2 are still blocked: lifting the block before the reload
      // let the upload's own retry deliver them in between (a race under load).
      await page.reload();
      await page.unrouteAll({ behavior: "ignoreErrors" });
      await expect(shared.vaults.fileRow(first.name)).toContainText("drop the same file again", {
        timeout: 20_000,
      });
    });
    const sent: number[] = [];
    page.on("request", (request) => {
      const match = /\/chunks\/(\d+)$/.exec(request.url());
      if (request.method() === "PUT" && match) sent.push(Number(match[1]));
    });
    await test.step("A look-alike file is dropped: refused as a resume, uploaded from the start", async () => {
      await dropFiles(page, shared.vaults.dropArea, [lookalike]);
      await expect(shared.vaults.filesMessage).toContainText(
        "is not the file that was being uploaded",
        { timeout: 20_000 },
      );
      await expect(shared.vaults.fileRow(first.name)).toHaveAttribute("data-state", "ready", {
        timeout: 60_000,
      });
      await snap("restarted");
      expect(sent.sort()).toEqual([0, 1, 2]);
      const rows = await query<{ id: string; enc_payload: Buffer }>(
        "SELECT id, enc_payload FROM vault_items WHERE vault_id = $1 AND type = 'file'",
        [shared.serverId],
      );
      expect(rows).toHaveLength(1);
      expect(rows[0].id).not.toBe(original.id);
      expect(rows[0].enc_payload.equals(original.manifest)).toBe(false);
      expect(await chunkFiles(shared.serverId, original.id)).toEqual([]);
    });
    await test.step("The download is the look-alike's bytes", async () => {
      await page.getByRole("button", { name: `Download ${first.name}` }).click();
      await expect(shared.vaults.filesMessage).toHaveText(`${first.name} downloaded.`, {
        timeout: 60_000,
      });
      expect(await privateFileHash(page, `picked-${first.name}`)).toBe(
        sha256(fileContent(lookalike.size, lookalike.marker)),
      );
    });
  });

  test("04 Removing a file removes it for the viewer live and deletes its stored chunks", async ({
    page,
    browser,
    newApi,
  }, testInfo) => {
    const shared = await ownerWithVault(page, browser, newApi);
    const { context, viewer } = await viewerOn(browser, testInfo, shared, WITHOUT_PICKER);
    const f = file("echo-remove.txt", 5000);
    try {
      await shared.vaults.fileInput.setInputFiles([f]);
      await expect(viewer.download(f.name)).toBeVisible({ timeout: 30_000 });
      const [row] = await fileRows(shared.serverId);
      expect(await chunkFiles(shared.serverId, row.id)).toEqual(["0"]);

      await page.getByRole("button", { name: `Remove ${f.name}` }).click();
      await expect(viewer.fileRow(f.name)).toHaveCount(0, { timeout: 10_000 });
      await expect(shared.vaults.fileRow(f.name)).toHaveCount(0);
      expect(await fileRows(shared.serverId)).toHaveLength(0);
      expect(await chunkFiles(shared.serverId, row.id)).toEqual([]);
    } finally {
      await context.close();
    }
  });

  test("05 Without the File System Access API the download goes through the private file system and still matches; the owner downloads the same way", async ({
    page,
    browser,
    newApi,
  }, testInfo) => {
    test.setTimeout(120_000);
    const shared = await ownerWithVault(page, browser, newApi);
    await page.addInitScript(WITHOUT_PICKER);
    await page.reload();
    const {
      context,
      page: viewerPage,
      viewer,
    } = await viewerOn(browser, testInfo, shared, WITHOUT_PICKER);
    const f = file("foxtrot-fallback.bin", CHUNK + 4321);
    try {
      expect(await viewerPage.evaluate(() => "showSaveFilePicker" in window)).toBe(false);
      await shared.vaults.fileInput.setInputFiles([f]);
      await expect(viewer.download(f.name)).toBeVisible({ timeout: 60_000 });
      const saved = await downloadVia(viewerPage, viewer.download(f.name));
      expect(saved).toEqual({ name: f.name, hash: sha256(f.buffer) });
      expect((await privateEntries(viewerPage)).some((n) => n.startsWith("zara-download-"))).toBe(
        true,
      );

      const own = await downloadVia(page, page.getByRole("button", { name: `Download ${f.name}` }));
      expect(own).toEqual({ name: f.name, hash: sha256(f.buffer) });
    } finally {
      await context.close();
    }
  });

  test("06 Adversarial: stored chunks and the database hold no plaintext and no file name; a chunk altered or swapped in storage makes the download fail and saves nothing", async ({
    page,
    browser,
    newApi,
  }, testInfo) => {
    test.setTimeout(150_000);
    const shared = await ownerWithVault(page, browser, newApi);
    const {
      context,
      page: viewerPage,
      viewer,
    } = await viewerOn(browser, testInfo, shared, WITHOUT_PICKER);
    const marker = "ZARA-E2E-PLAINTEXT-MARKER-0629";
    const f = file("golf-confidential-plan.txt", 2 * CHUNK + 900, marker);
    let downloads = 0;
    viewerPage.on("download", () => (downloads += 1));
    try {
      await shared.vaults.fileInput.setInputFiles([f]);
      await expect(viewer.download(f.name)).toBeVisible({ timeout: 60_000 });
      const [row] = await fileRows(shared.serverId);

      await test.step("Neither the chunks nor any column hold the content or the name", async () => {
        const stored = await storedBytes(shared.serverId);
        expect(stored.length).toBe(f.buffer.length + 3 * 16);
        expect(stored.includes(Buffer.from(marker))).toBe(false);
        expect(stored.includes(Buffer.from(f.name))).toBe(false);
        expect(
          await columnsContaining({
            text: [marker, f.name],
            bytes: [Buffer.from(marker), Buffer.from(f.name)],
          }),
        ).toEqual([]);
      });

      for (const [label, alter] of [
        ["altered", () => tamperChunk(shared.serverId, row.id, 1)],
        ["swapped", () => swapChunks(shared.serverId, row.id, 0, 1)],
      ] as const) {
        await test.step(`A chunk ${label} in storage: the download fails and nothing is saved`, async () => {
          const restore = await alter();
          try {
            // Both steps end with the same message: wait for this download's own first chunk,
            // so the second step cannot pass on the first step's message.
            const firstChunk = viewerPage.waitForResponse((r) =>
              r.url().includes(`/items/${row.id}/chunks/0`),
            );
            await viewer.download(f.name).click();
            await firstChunk;
            await expect(viewer.download(f.name)).toBeVisible({ timeout: 60_000 });
            await expect
              .poll(
                async () =>
                  (await privateEntries(viewerPage)).filter((n) => n.startsWith("zara-download-")),
                { timeout: 30_000 },
              )
              .toEqual([]);
            await expect(viewer.filesMessage).toHaveText(
              "This file did not pass verification. Nothing was saved.",
            );
            expect(downloads).toBe(0);
            await snapPage(viewerPage, testInfo, label === "altered" ? 1 : 2, `${label}-refused`);
          } finally {
            await restore();
          }
        });
      }

      await test.step("Restored, the same file downloads and matches", async () => {
        const saved = await downloadVia(viewerPage, viewer.download(f.name));
        expect(saved.hash).toBe(sha256(f.buffer));
      });
    } finally {
      await context.close();
    }
  });

  test("07 Keyboard only: the owner uploads through the picker and the viewer downloads; both pages pass the accessibility scan", async ({
    page,
    browser,
    newApi,
    expectAccessible,
  }, testInfo) => {
    test.setTimeout(120_000);
    const shared = await ownerWithVault(page, browser, newApi);
    const {
      context,
      page: viewerPage,
      viewer,
    } = await viewerOn(browser, testInfo, shared, WITHOUT_PICKER);
    const f = file("hotel-keyboard.txt", 2048);
    try {
      await test.step("Tab to the file picker, open it with the keyboard, choose the file", async () => {
        await tabTo(page, shared.vaults.fileInput);
        const [chooser] = await Promise.all([
          page.waitForEvent("filechooser"),
          page.keyboard.press("Space"),
        ]);
        await chooser.setFiles([f]);
        await expect(shared.vaults.fileRow(f.name)).toHaveAttribute("data-state", "ready", {
          timeout: 30_000,
        });
        await expectAccessible(page);
      });
      await test.step("The viewer tabs to Download and presses Enter", async () => {
        const button = viewer.download(f.name);
        await expect(button).toBeVisible({ timeout: 20_000 });
        await tabTo(viewerPage, button);
        const [download] = await Promise.all([
          viewerPage.waitForEvent("download"),
          viewerPage.keyboard.press("Enter"),
        ]);
        expect(await savedHash(download)).toBe(sha256(f.buffer));
        await expectAccessible(viewerPage);
      });
      const [{ n }] = await query<{ n: string }>(
        "SELECT count(*) AS n FROM vault_items WHERE vault_id = $1 AND type = 'file'",
        [shared.serverId],
      );
      expect(Number(n)).toBe(1);
    } finally {
      await context.close();
    }
  });
});
