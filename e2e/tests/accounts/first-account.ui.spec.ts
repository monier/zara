import * as allure from "allure-js-commons";
import { ADMIN } from "../../helpers/accounts";
import { query } from "../../helpers/db";
import { expect, test } from "../../fixtures/test";
import { AuthPage } from "../../pages/AuthPage";
import { OwnerPage } from "../../pages/OwnerPage";

// Runs first, alone (Playwright project "first-account"), while the main instance is still empty.
// It also creates the administrator later scenarios rely on (helpers/accounts.ts → ADMIN).

test.describe("Accounts — the first account @ui @smoke", () => {
  test.beforeEach(async () => {
    await allure.epic("Scenarios");
    await allure.feature("Accounts");
  });

  test("01 On an empty instance, the first registration lands on the vault list as its administrator", async ({
    page,
    snap,
    expectAccessible,
  }) => {
    const auth = new AuthPage(page);
    const owner = new OwnerPage(page);

    await test.step("The register tab says the first account becomes the administrator", async () => {
      await auth.open("register");
      await expect(auth.notice).toBeVisible();
      await expect(
        page.getByText("The first account on this instance becomes its administrator."),
      ).toBeVisible();
      await expectAccessible(page);
    });

    await test.step("Register the first account", async () => {
      await auth.fillRegistration(ADMIN.email, ADMIN.password);
      await snap("register-first-account-before");
      await auth.submitRegister.click();
      await expect(owner.vaultsHeading).toBeVisible({ timeout: 15_000 });
      await expect(owner.emptyVaults).toBeVisible();
      await expect(owner.accountEmail).toHaveText(ADMIN.email);
      await snap("register-first-account-after");
    });

    await test.step("The account is the administrator and can open the administration", async () => {
      const me = await owner.fetchJson("/api/v1/auth/me");
      expect(me.status).toBe(200);
      expect(me.body.data).toMatchObject({
        account: {
          email: ADMIN.email,
          role: "SuperAdmin",
          status: "active",
          permissions: ["Global-ReadWrite"],
        },
      });
      const users = await owner.fetchJson("/api/v1/admin/users");
      expect(users.status).toBe(200);
      const rows = await query<{ role_code: string; status: string }>(
        "SELECT role_code, status FROM users",
      );
      expect(rows).toEqual([{ role_code: "SuperAdmin", status: "active" }]);
    });

    await test.step("The vault list meets the accessibility checks", async () => {
      await expectAccessible(page);
    });

    await test.step("Sign-in now names approval instead of the first account", async () => {
      await owner.signOut.click();
      await expect(auth.submitSignIn).toBeVisible();
      await auth.registerTab.click();
      await expect(page.getByText("An administrator approves new registrations.")).toBeVisible();
      await snap("register-after-first-account");
    });
  });
});
