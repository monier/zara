import * as allure from "allure-js-commons";
import { newActor } from "../../helpers/admin";
import { query } from "../../helpers/db";
import { fileContent, vaultHasChunks } from "../../helpers/files";
import { expiryJobs, vaultRowExists } from "../../helpers/jobs";
import { browserOwner } from "../../helpers/vaults";
import { expect, snapPage, test } from "../../fixtures/test";
import { OwnerPage } from "../../pages/OwnerPage";
import { VaultPage } from "../../pages/VaultPage";
import { ViewerPage } from "../../pages/ViewerPage";

// The Jobs page is administration: a Standard user is never shown it. Deleting a vault from its
// page is immediate — no job is involved, and its planned expiry job goes with it.

test.describe("Retention — the Jobs page is for SuperAdmins only @ui", () => {
  test.beforeEach(async () => {
    await allure.epic("Scenarios");
    await allure.feature("Retention");
  });

  test("01 A Standard user sees no Jobs link, and typing /jobs lands on the vault list", async ({
    page,
    browser,
    newApi,
    snap,
  }) => {
    await test.step("The header of a Standard user has no Jobs link", async () => {
      await browserOwner(page, browser, newApi);
      await expect(page.getByRole("link", { name: "Vaults" })).toBeVisible();
      await expect(page.getByRole("link", { name: "Jobs" })).toHaveCount(0);
      await expect(page.getByRole("link", { name: "Settings" })).toHaveCount(0);
      await snap("standard-header");
    });

    await test.step("Opening /jobs or a run's page goes back to the vault list", async () => {
      for (const path of ["/jobs", "/jobs/runs/1"]) {
        await page.goto(path);
        await expect(new OwnerPage(page).vaultsHeading).toBeVisible();
        expect(new URL(page.url()).pathname).toBe("/");
      }
    });
  });

  test("14 Delete vault now is immediate: rows, items and chunks are gone at once, the viewer sees it gone, and no expiry job is left or run", async ({
    page,
    browser,
    newApi,
    snap,
  }, testInfo) => {
    test.setTimeout(120_000);
    const vaults = new VaultPage(page);
    let serverId = "";
    let link = "";
    let password = "";
    await test.step("An owner's vault holds text and a file, and has its expiry job planned", async () => {
      await browserOwner(page, browser, newApi);
      serverId = await vaults.create();
      await vaults.editor(1).click();
      await page.keyboard.type("Deleted by hand");
      await vaults.saved();
      await vaults.fileInput.setInputFiles([
        {
          name: "hand.bin",
          mimeType: "application/octet-stream",
          buffer: fileContent(3000, "hand"),
        },
      ]);
      await expect(vaults.fileRow("hand.bin")).toBeVisible({ timeout: 20_000 });
      link = (await vaults.shareLink.textContent()) ?? "";
      password = (await vaults.sharePassword.textContent()) ?? "";
      expect((await expiryJobs(serverId)).map((j) => j.state)).toEqual(["scheduled"]);
    });

    const viewerActor = await newActor(browser, testInfo, "viewer");
    const viewer = new ViewerPage(viewerActor.page);
    await test.step("A viewer has it open, file included", async () => {
      await viewer.goto(link);
      await viewer.enter(password);
      await expect(viewer.block(1)).toHaveText("Deleted by hand", { timeout: 15_000 });
      await expect(viewer.download("hand.bin")).toBeVisible({ timeout: 20_000 });
      expect(await vaultHasChunks(serverId)).toBe(true);
    });

    await test.step("The owner deletes it from its page", async () => {
      await vaults.deleteVault.click();
      await vaults.confirmDelete.click();
      await expect(new OwnerPage(page).vaultsHeading).toBeVisible();
      await snap("after-delete");
    });

    await test.step("At once: no row, no item, no stored chunk, and no expiry job left behind or run", async () => {
      expect(await vaultRowExists(serverId)).toBe(false);
      expect(await query("SELECT 1 FROM vault_items WHERE vault_id = $1", [serverId])).toHaveLength(
        0,
      );
      expect(await vaultHasChunks(serverId)).toBe(false);
      expect(await expiryJobs(serverId), "the planned job went with the vault; none ran").toEqual(
        [],
      );
    });

    await test.step("The viewer on the page is moved to the unavailable screen", async () => {
      await expect(viewer.unavailable).toBeVisible({ timeout: 15_000 });
      await snapPage(viewerActor.page, testInfo, 2, "viewer-unavailable");
    });
    await viewerActor.context.close();
  });
});
