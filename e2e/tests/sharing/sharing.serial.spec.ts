import * as allure from "allure-js-commons";
import { newActor } from "../../helpers/admin";
import { ApiViewer, b64url, setShareClockOffset, shareRow, vaultTag } from "../../helpers/sharing";
import { apiOwner, browserOwner } from "../../helpers/vaults";
import { expect, snapPage, test } from "../../fixtures/test";
import { VaultPage } from "../../pages/VaultPage";
import { ViewerPage } from "../../pages/ViewerPage";

// instance-wide: these scenarios move the share-password clock of every instance forward (the
// e2e-only seam: settings key test.clockOffsetSeconds, honoured because the e2e Compose file sets
// ZARA_E2E_TEST_CLOCK=enabled) to pass the 30-second waits and the 24-hour lock without sleeping.
// They run alone and put the clock back.

const MINUTE = 60;
const DAY = 24 * 60 * MINUTE;

test.describe("Sharing — the 24-hour lock, with the server clock moved @ui @api", () => {
  test.beforeEach(async () => {
    await allure.epic("Scenarios");
    await allure.feature("Sharing");
    await setShareClockOffset(0);
  });
  test.afterEach(async () => {
    await setShareClockOffset(0);
  });

  test("20 Three wrong passwords lock the viewer for 24 hours; a fourth is refused and not counted; the window rolls", async ({
    browser,
    newApi,
  }) => {
    const owner = await apiOwner(browser, newApi);
    const tag = b64url(16);
    const verifier = b64url(32);
    const vault = await owner.createVault({ tag, verifier });
    const viewer = await ApiViewer.create(newApi, tag);
    await viewer.greet();
    let offset = 0;

    await test.step("Three failures, 31 server-seconds apart", async () => {
      for (let i = 1; i <= 3; i++) {
        const response = await viewer.fail();
        expect(response.status()).toBe(401);
        const data = (await response.json()).data;
        expect(data.attemptsLeft).toBe(3 - i);
        if (i === 3) {
          expect(data.retryAt).toBeNull();
          expect(data.lockedForSeconds).toBeGreaterThan(DAY - 2 * MINUTE - 5);
          expect(data.lockedForSeconds).toBeLessThanOrEqual(DAY);
        }
        offset += 31;
        await setShareClockOffset(offset);
      }
    });
    await test.step("A fourth — even the right password — is refused and not counted", async () => {
      const refused = await viewer.unlock(verifier);
      expect(refused.status()).toBe(429);
      expect((await refused.json()).code).toBe("SHARE_LOCKED");
      expect((await shareRow(vault.id)).failed_total).toBe(3);
    });
    await test.step("Still locked 23 hours later", async () => {
      await setShareClockOffset(23 * 60 * MINUTE);
      expect((await viewer.unlock(verifier)).status()).toBe(429);
      expect((await shareRow(vault.id)).failed_total).toBe(3);
    });
    await test.step("Once the first failure is 24 hours old, one attempt is back and the right password opens", async () => {
      await setShareClockOffset(DAY + 5);
      const greeting = await viewer.greet();
      expect(greeting.attemptsLeft).toBe(1);
      expect((await viewer.unlock(verifier)).status()).toBe(200);
      expect((await viewer.read()).status()).toBe(200);
    });
  });

  test("21 The gate shows the 30-second countdown and the 24-hour lock from the server's values", async ({
    page,
    browser,
    newApi,
    expectAccessible,
  }, testInfo) => {
    await browserOwner(page, browser, newApi);
    const vaults = new VaultPage(page);
    const serverId = await vaults.create();
    const link = (await vaults.shareLink.textContent()) ?? "";
    const password = (await vaults.sharePassword.textContent()) ?? "";
    const wrong = password === "AAAAAA" ? "BBBBBB" : "AAAAAA";
    const { context, page: viewerPage } = await newActor(browser, testInfo, "viewer");
    try {
      const viewer = new ViewerPage(viewerPage);
      await viewer.goto(link);
      for (let i = 1; i <= 3; i++) {
        await viewer.enter(wrong);
        if (i < 3) {
          await expect(viewer.message).toContainText(
            `${3 - i} attempt${3 - i === 1 ? "" : "s"} left today.`,
          );
          await setShareClockOffset(31 * i);
          await viewerPage.reload();
        }
      }
      await expect(viewer.message).toHaveText(/^Too many attempts\. Try again in 23h 5\dm\.$/);
      await expect(viewer.passwordField).toBeDisabled();
      await snapPage(viewerPage, testInfo, 1, "locked");
      await expectAccessible(viewerPage);
      await viewerPage.reload();
      await expect(viewer.message).toHaveText(/^Too many attempts\./, { timeout: 30_000 });
      expect((await shareRow(serverId)).failed_total).toBe(3);
      expect(await vaultTag(serverId)).toHaveLength(22);
    } finally {
      await context.close();
    }
  });
});
