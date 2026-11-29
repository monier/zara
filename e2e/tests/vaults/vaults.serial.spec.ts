import { randomUUID } from "node:crypto";
import * as allure from "allure-js-commons";
import { DEFAULT_SETTINGS, adminApi } from "../../helpers/admin";
import { apiOwner, browserOwner, randomPayload } from "../../helpers/vaults";
import { expect, test } from "../../fixtures/test";
import { VaultPage } from "../../pages/VaultPage";

// Lowered limits are instance-wide: this runs in the `instance-wide` project, alone, and restores
// the defaults.

const MiB = 1024 ** 2;

test.describe.configure({ mode: "serial" });

test.describe("Vaults — limits follow the settings @ui @api", () => {
  test.beforeEach(async () => {
    await allure.epic("Scenarios");
    await allure.feature("Vaults");
  });

  test("15 Lowered limits are enforced at once: the vault page says how many blocks a vault holds, and the API names the new text limit", async ({
    page,
    browser,
    newApi,
    snap,
  }) => {
    const admin = await adminApi(browser, await newApi());
    const vaults = new VaultPage(page);
    try {
      await test.step("The SuperAdmin lowers the limits to 2 items and 1 MiB of text", async () => {
        await admin.putSettings({
          ...DEFAULT_SETTINGS,
          limits: { ...DEFAULT_SETTINGS.limits, itemsPerVault: 2, textItemBytes: MiB },
        });
      });

      await test.step("A third block is refused on the vault page, with the limit in the message", async () => {
        await browserOwner(page, browser, newApi);
        await vaults.create();
        await vaults.addText.click();
        await expect(vaults.blocks).toHaveCount(2);
        await vaults.addText.click();
        await expect(vaults.error).toHaveText("A vault can hold at most 2 items.");
        await expect(vaults.blocks).toHaveCount(2);
        await snap("third-block-refused");
      });

      await test.step("A text over 1 MiB is refused with the new value", async () => {
        const owner = await apiOwner(browser, newApi, admin);
        const vault = await owner.createVault();
        const response = await owner.call("POST", `/api/v1/vaults/${vault.id}/items`, {
          id: randomUUID(),
          type: "text",
          encPayload: randomPayload(MiB + 1),
        });
        expect(response.status()).toBe(422);
        expect(await response.json()).toMatchObject({
          code: "TEXT_TOO_LARGE",
          message: "A text block can hold at most 1 MiB.",
          data: { limit: MiB },
        });
      });
    } finally {
      await admin.putSettings(DEFAULT_SETTINGS);
    }
  });
});
