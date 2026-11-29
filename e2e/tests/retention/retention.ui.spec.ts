import * as allure from "allure-js-commons";
import { browserOwner } from "../../helpers/vaults";
import { expect, test } from "../../fixtures/test";
import { OwnerPage } from "../../pages/OwnerPage";

// The Jobs page is administration: a Standard user is never shown it.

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
});
