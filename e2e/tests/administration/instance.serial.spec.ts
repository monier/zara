import * as allure from "allure-js-commons";
import {
  ADMIN,
  CSRF,
  PASSWORD,
  apiRegistration,
  newClientAddress,
  uniqueEmail,
} from "../../helpers/accounts";
import { AdminApi, DEFAULT_SETTINGS, adminApi, apiSignIn } from "../../helpers/admin";
import { query } from "../../helpers/db";
import { settleTemporaryPassword } from "../../helpers/vaults";
import { expect, test } from "../../fixtures/test";
import { AuthPage } from "../../pages/AuthPage";
import { OwnerPage } from "../../pages/OwnerPage";
import { SettingsPage } from "../../pages/SettingsPage";
import { UsersPage } from "../../pages/UsersPage";

// Instance-wide state — automatic approval, the limits, and "only one SuperAdmin left" — would
// change what parallel scenarios see. These run in the `instance-wide` project, after every other
// project and one at a time, and restore what they change.

const PEER_URL = process.env.E2E_PEER_URL ?? "http://api-peer:8080";

test.describe.configure({ mode: "serial" });

test.describe("Administration — instance-wide settings and the last SuperAdmin @ui @api", () => {
  test.beforeEach(async () => {
    await allure.epic("Scenarios");
    await allure.feature("Administration");
  });

  test("11 With automatic approval on, a new registration is active at once", async ({
    page,
    browser,
    newApi,
    snap,
  }) => {
    const settings = new SettingsPage(page);
    const admin = await adminApi(browser, await newApi());
    const auto = uniqueEmail("auto-approved");

    try {
      await test.step("The SuperAdmin turns automatic approval on", async () => {
        await new AuthPage(page).signIn(ADMIN.email, ADMIN.password);
        await expect(new OwnerPage(page).vaultsHeading).toBeVisible({ timeout: 20_000 });
        await settings.open();
        await expect(settings.autoApprove).not.toBeChecked();
        await settings.autoApprove.check();
        await settings.save.click();
        await expect(settings.saved).toBeVisible();
        await snap("auto-approve-on");
        expect((await admin.settings()).registration.autoApprove).toBe(true);
      });

      await test.step("A new registration lands on the vault list, not on the waiting screen", async () => {
        await new OwnerPage(page).signOutAndWait();
        const auth = new AuthPage(page);
        await auth.open("register");
        await expect(page.getByText("An administrator approves new registrations.")).toHaveCount(0);
        await auth.fillRegistration(auto, PASSWORD);
        await auth.submitRegister.click();
        await expect(new OwnerPage(page).vaultsHeading).toBeVisible({ timeout: 20_000 });
        await snap("auto-approved-vaults");
        expect((await admin.user(auto)).status).toBe("active");
      });

      await test.step("Turned off again, the next registration waits", async () => {
        await admin.putSettings({
          ...(await admin.settings()),
          registration: { autoApprove: false },
        });
        const client = await newApi({ clientAddress: newClientAddress() });
        const register = await client.post("/api/v1/auth/register", {
          headers: CSRF,
          data: apiRegistration(uniqueEmail("after-auto")).body,
        });
        expect((await register.json()).data.account.status).toBe("pending");
      });
    } finally {
      await admin.putSettings(DEFAULT_SETTINGS);
    }
  });

  test("12 A changed limit is enforced by the API and survives a restart", async ({
    page,
    browser,
    newApi,
    snap,
  }) => {
    const settings = new SettingsPage(page);
    const admin = await adminApi(browser, await newApi());
    const peer = new AdminApi(await newApi({ baseURL: PEER_URL }), admin.cookie);

    try {
      await test.step("The SuperAdmin changes Items per vault and Text item in the Settings page", async () => {
        await new AuthPage(page).signIn(ADMIN.email, ADMIN.password);
        await expect(new OwnerPage(page).vaultsHeading).toBeVisible({ timeout: 20_000 });
        await settings.open();
        await settings.items.fill("42");
        await settings.textItem.fill("2");
        await snap("limits-before-save");
        await settings.save.click();
        await expect(settings.saved).toBeVisible();
        await snap("limits-saved");
      });

      await test.step("Another instance — a process that never saw the change, as after a restart — serves the new values", async () => {
        const stored = await peer.settings();
        expect(stored.limits.itemsPerVault).toBe(42);
        expect(stored.limits.textItemBytes).toBe(2 * 1024 * 1024);
        expect(stored.vault.maxLifetimeHours).toBe(168);
        const rows = await query<{ value: unknown }>(
          "SELECT value FROM settings WHERE key = 'limits.itemsPerVault'",
        );
        expect(rows[0].value).toBe(42);
        await page.reload();
        await expect(settings.items).toHaveValue("42");
      });

      await test.step("Values outside their bounds are refused by the API and change nothing", async () => {
        const current = await admin.settings();
        const refused = [
          { ...current, vault: { defaultLifetimeHours: 5, maxLifetimeHours: 169 } },
          { ...current, vault: { defaultLifetimeHours: 24, maxLifetimeHours: 12 } },
          { ...current, limits: { ...current.limits, textItemBytes: 16 * 1024 * 1024 + 1 } },
          { ...current, limits: { ...current.limits, fileBytes: 2 * 1024 ** 3 + 1 } },
          { ...current, limits: { ...current.limits, itemsPerVault: 1001 } },
          { ...current, accounts: { retentionDays: 29 } },
        ];
        for (const body of refused) {
          const response = await admin.call("PUT", "/api/v1/admin/settings", body);
          expect(response.status(), JSON.stringify(body)).toBe(400);
          expect((await response.json()).code).toBe("VALIDATION_ERROR");
        }
        expect(await peer.settings()).toEqual(current);
      });

      await test.step("The page reports a refused value in words", async () => {
        await settings.items.fill("5000");
        await settings.items.evaluate((input) => input.removeAttribute("max"));
        await settings.save.click();
        await expect(settings.error).toContainText(
          "limits.itemsPerVault must be between 1 and 1000",
        );
        await snap("limit-refused");
      });
    } finally {
      await admin.putSettings(DEFAULT_SETTINGS);
    }
  });

  test("13 The last SuperAdmin cannot be deleted, disabled or demoted — in the page and through the API", async ({
    page,
    browser,
    newApi,
    snap,
  }) => {
    const users = new UsersPage(page);
    const api = await newApi();
    const admin = await adminApi(browser, api);
    const adminUser = await admin.user(ADMIN.email);

    await test.step("Every other SuperAdmin left by earlier scenarios is made Standard", async () => {
      for (const user of await admin.users()) {
        if (user.role === "SuperAdmin" && user.email !== ADMIN.email && user.status === "active") {
          await admin.update(user.email, { role: "Standard" });
        }
      }
      expect((await admin.user(ADMIN.email)).lastAdministrator).toBe(true);
    });

    await test.step("The page offers no way to demote, disable or delete the last SuperAdmin", async () => {
      await new AuthPage(page).signIn(ADMIN.email, ADMIN.password);
      await expect(new OwnerPage(page).vaultsHeading).toBeVisible({ timeout: 20_000 });
      await users.open();
      await expect(users.role(ADMIN.email)).toBeDisabled();
      await expect(users.action("Disable", ADMIN.email)).toBeDisabled();
      await expect(users.action("Delete", ADMIN.email)).toBeDisabled();
      await snap("last-superadmin-row");
    });

    await test.step("The API refuses all three with LAST_ADMINISTRATOR", async () => {
      const url = `/api/v1/admin/users/${adminUser.id}`;
      for (const [method, data] of [
        ["PUT", { email: ADMIN.email, role: "Standard", status: "active" }],
        ["PUT", { email: ADMIN.email, role: "SuperAdmin", status: "disabled" }],
        ["DELETE", undefined],
      ] as const) {
        const response = await admin.call(method, url, data);
        expect(response.status(), `${method} ${JSON.stringify(data)}`).toBe(409);
        expect(await response.json()).toMatchObject({ code: "LAST_ADMINISTRATOR" });
      }
      const me = await api.get("/api/v1/auth/me", { headers: { Cookie: admin.cookie } });
      expect((await me.json()).data.account).toMatchObject({
        role: "SuperAdmin",
        status: "active",
      });
    });

    await test.step("Two SuperAdmins deleting each other at the same moment leave exactly one", async () => {
      const b = await admin.create(uniqueEmail("admin-b"), "SuperAdmin");
      const c = await admin.create(uniqueEmail("admin-c"), "SuperAdmin");
      // Each signs in and replaces its temporary password, which the server requires first.
      const signedIn = async (who: typeof b) => {
        const own = await newApi({ clientAddress: newClientAddress() });
        const cookie = await apiSignIn(own, who.user.email, who.keys.authKey);
        await settleTemporaryPassword(own, cookie, who.keys.authKey);
        return new AdminApi(api, cookie);
      };
      const asB = await signedIn(b);
      const asC = await signedIn(c);
      // Leave b and c as the only SuperAdmins.
      expect((await asB.update(ADMIN.email, { role: "Standard" })).role).toBe("Standard");

      const [byB, byC] = await Promise.all([
        asB.call("DELETE", `/api/v1/admin/users/${c.user.id}`),
        asC.call("DELETE", `/api/v1/admin/users/${b.user.id}`),
      ]);
      const survivor = byB.status() === 200 ? asB : asC;
      try {
        // The loser's request is refused by the guard (409) — or, when the winner's delete committed
        // before the loser's request was authenticated, by the missing session (401), or between the
        // session lookup and the permission lookup, by the permissions a deleted account no longer
        // has (403). Never both succeed.
        const outcomes = [byB.status(), byC.status()];
        expect(outcomes.filter((status) => status === 200)).toHaveLength(1);
        const refused = byB.status() === 200 ? byC : byB;
        expect([401, 403, 409]).toContain(refused.status());
        if (refused.status() === 409) {
          expect(await refused.json()).toMatchObject({ code: "LAST_ADMINISTRATOR" });
        }
        const [{ n }] = await query<{ n: string }>(
          "SELECT count(*) AS n FROM users WHERE status = 'active' AND role_code = 'SuperAdmin'",
        );
        expect(Number(n)).toBe(1);
      } finally {
        // Restore, whatever happened above, so the scenarios after this one keep their administrator:
        // the survivor makes the scenario administrator SuperAdmin again.
        await survivor.call("PUT", `/api/v1/admin/users/${adminUser.id}`, {
          email: ADMIN.email,
          role: "SuperAdmin",
          status: "active",
        });
      }
      const me = await api.get("/api/v1/auth/me", { headers: { Cookie: admin.cookie } });
      expect((await me.json()).data.account.permissions).toEqual(["Global-ReadWrite"]);
    });
  });
});
