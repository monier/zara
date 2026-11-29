import * as allure from "allure-js-commons";
import { DEFAULT_SETTINGS, adminApi } from "../../helpers/admin";
import { CHUNK, FileApi, MiB, fileContent, fileRows, randomChunk } from "../../helpers/files";
import { apiOwner, browserOwner } from "../../helpers/vaults";
import { expect, test } from "../../fixtures/test";
import { VaultPage } from "../../pages/VaultPage";

// Lowered file and vault limits are instance-wide: this runs in the `instance-wide` project,
// alone, and restores the defaults.

test.describe.configure({ mode: "serial" });

test.describe("Files — limits follow the settings @ui @api", () => {
  test.beforeEach(async () => {
    await allure.epic("Scenarios");
    await allure.feature("Files");
  });

  test("13 A file over the limit is refused before its upload starts; a vault over its quota refuses the next chunk and new files", async ({
    page,
    browser,
    newApi,
    snap,
  }) => {
    test.setTimeout(120_000);
    const admin = await adminApi(browser, await newApi());
    try {
      await test.step("With the file limit at 1 MiB, a 2 MiB file is refused on the page; no chunk is sent", async () => {
        await admin.putSettings({
          ...DEFAULT_SETTINGS,
          limits: { ...DEFAULT_SETTINGS.limits, fileBytes: MiB },
        });
        await browserOwner(page, browser, newApi);
        const vaults = new VaultPage(page);
        const serverId = await vaults.create();
        await expect(vaults.dropArea).toContainText("Up to 1 MiB per file");
        const puts: string[] = [];
        page.on("request", (r) => {
          if (r.method() !== "GET" && r.url().includes("/items")) puts.push(r.url());
        });
        await vaults.fileInput.setInputFiles([
          {
            name: "india-big.bin",
            mimeType: "application/octet-stream",
            buffer: fileContent(2 * MiB, "india"),
          },
        ]);
        await expect(vaults.filesMessage).toHaveText("india-big.bin is larger than 1 MiB.");
        expect(puts).toEqual([]);
        expect(await fileRows(serverId)).toHaveLength(0);
        await snap("file-too-large");
      });

      await test.step("The API refuses the same file, naming the limit", async () => {
        const owner = await apiOwner(browser, newApi, admin);
        const vault = await owner.createVault();
        const { response } = await new FileApi(owner).create(vault.id, 2 * MiB);
        expect(response.status()).toBe(422);
        expect(await response.json()).toMatchObject({
          code: "FILE_TOO_LARGE",
          data: { limit: MiB },
        });
      });

      await test.step("With a 10 MiB vault, an 8 MiB upload starts; lowered to 5 MiB, the next chunk is refused", async () => {
        await admin.putSettings({
          ...DEFAULT_SETTINGS,
          limits: { ...DEFAULT_SETTINGS.limits, vaultBytes: 10 * MiB },
        });
        const owner = await apiOwner(browser, newApi, admin);
        const files = new FileApi(owner);
        const vault = await owner.createVault();
        const size = 2 * CHUNK;
        const id = await files.createOk(vault.id, size);
        const second = await files.create(vault.id, 3 * MiB);
        expect(
          second.response.status(),
          "8 MiB reserved + 3 MiB > 10 MiB: refused before any byte",
        ).toBe(422);
        expect((await second.response.json()).code).toBe("VAULT_TOO_LARGE");
        expect((await files.put(vault.id, id, 0, randomChunk(size, 0))).status).toBe(200);

        await admin.putSettings({
          ...DEFAULT_SETTINGS,
          limits: { ...DEFAULT_SETTINGS.limits, vaultBytes: 5 * MiB },
        });
        const next = await files.put(vault.id, id, 1, randomChunk(size, 1));
        expect(next.status).toBe(422);
        expect(next.body).toMatchObject({ code: "VAULT_TOO_LARGE", data: { limit: 5 * MiB } });
        expect(next.body.message).toBe("A vault can hold at most 5 MiB in total.");
        const [row] = await fileRows(vault.id);
        expect(row.state).toBe("uploading");
      });
    } finally {
      await admin.putSettings(DEFAULT_SETTINGS);
    }
  });
});
