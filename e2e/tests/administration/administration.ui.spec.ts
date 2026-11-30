import type { Page, Request, Response } from "@playwright/test";
import * as allure from "allure-js-commons";
import {
  ADMIN,
  CSRF,
  PASSWORD,
  apiRegistration,
  newClientAddress,
  uniqueEmail,
} from "../../helpers/accounts";
import { AdminApi, adminApi, newActor } from "../../helpers/admin";
import { columnsContaining } from "../../helpers/db";
import { expect, snapPage, test } from "../../fixtures/test";
import { AuthPage } from "../../pages/AuthPage";
import { OwnerPage } from "../../pages/OwnerPage";
import { SettingsPage } from "../../pages/SettingsPage";
import { UsersPage } from "../../pages/UsersPage";

// Scenarios that change instance-wide state (automatic approval, limits, the last SuperAdmin) run
// alone in the `instance-wide` project (instance.serial.spec.ts); these run in parallel with the
// rest of the suite and only touch accounts they create.

const UNIFORM = "The email or password is incorrect.";

async function signInAsAdmin(page: Page): Promise<void> {
  await new AuthPage(page).signIn(ADMIN.email, ADMIN.password);
  await expect(new OwnerPage(page).vaultsHeading).toBeVisible({ timeout: 20_000 });
}

/** Registers through the screen in `page` and returns once the waiting screen shows. */
async function registerPending(page: Page, email: string): Promise<void> {
  await new AuthPage(page).register(email, PASSWORD);
  await expect(new OwnerPage(page).pendingHeading).toBeVisible({ timeout: 20_000 });
}

/**
 * Presses Tab (or Shift+Tab, for a control before the focus) until `target` has focus — keyboard
 * only — failing after `max` presses.
 */
async function tabTo(
  page: Page,
  target: ReturnType<Page["locator"]>,
  max = 80,
  key: "Tab" | "Shift+Tab" = "Tab",
): Promise<void> {
  for (let i = 0; i < max; i++) {
    if (await target.evaluate((el) => el === document.activeElement)) return;
    await page.keyboard.press(key);
  }
  throw new Error("target never received focus with Tab");
}

test.describe("Administration — users and settings @ui", () => {
  test.beforeEach(async () => {
    await allure.epic("Scenarios");
    await allure.feature("Administration");
  });

  test("01 The SuperAdmin approves a pending registration, which then signs in to the vault list, and rejecting removes another", async ({
    page,
    browser,
    newApi,
    snap,
    expectAccessible,
  }, testInfo) => {
    const users = new UsersPage(page);
    const approvedEmail = uniqueEmail("approve-me");
    const rejectedEmail = uniqueEmail("reject-me");
    const member = await newActor(browser, testInfo, "member");
    const stranger = await newApi({ clientAddress: newClientAddress() });
    const rejected = apiRegistration(rejectedEmail);

    try {
      await test.step("Two people register and wait for approval", async () => {
        await registerPending(member.page, approvedEmail);
        expect(
          (
            await stranger.post("/api/v1/auth/register", { headers: CSRF, data: rejected.body })
          ).status(),
        ).toBe(201);
      });

      await test.step("The SuperAdmin sees the pending count and both registrations, pending first", async () => {
        await signInAsAdmin(page);
        await expect(users.usersLink).toBeVisible();
        await expect(users.pendingCount).toBeVisible();
        await users.usersLink.click();
        await expect(users.heading).toBeVisible();
        await expect(users.row(approvedEmail)).toBeVisible();
        await expect(users.status(approvedEmail)).toHaveText("Pending");
        await expect(users.role(approvedEmail)).toBeDisabled();
        const statuses = await page
          .getByTestId("user-row")
          .locator("td:nth-child(3)")
          .allTextContents();
        const firstNotPending = statuses.findIndex((status) => status !== "Pending");
        expect(firstNotPending).toBeGreaterThan(0);
        expect(statuses.slice(firstNotPending)).not.toContain("Pending");
        await snap("pending-registrations");
        await expectAccessible(page);
      });

      await test.step("Approve: the row turns active", async () => {
        await users.action("Approve", approvedEmail).click();
        await expect(users.notice(`${approvedEmail} approved.`)).toBeVisible();
        await expect(users.status(approvedEmail)).toHaveText("Active");
        await snap("approved");
      });

      await test.step("The approved user's next load opens the vault list, and signing in again does too", async () => {
        const owner = new OwnerPage(member.page);
        await member.page.reload();
        await expect(owner.vaultsHeading).toBeVisible({ timeout: 15_000 });
        await snapPage(member.page, testInfo, 10, "approved-user-vaults");
        await owner.signOutAndWait();
        await new AuthPage(member.page).signIn(approvedEmail, PASSWORD);
        await expect(owner.vaultsHeading).toBeVisible({ timeout: 20_000 });
        await expect(owner.accountEmail).toHaveText(approvedEmail);
      });

      await test.step("Reject asks first, then removes the registration", async () => {
        await users.action("Reject", rejectedEmail).click();
        await expect(users.dialog).toBeVisible();
        await expect(users.dialog).toContainText(
          `The registration of ${rejectedEmail} is deleted.`,
        );
        await snap("reject-confirmation");
        await users.confirm("Reject");
        await expect(
          users.notice(`The registration of ${rejectedEmail} was rejected.`),
        ).toBeVisible();
        await expect(users.row(rejectedEmail)).toHaveCount(0);
        const login = await stranger.post("/api/v1/auth/login", {
          headers: CSRF,
          data: { email: rejectedEmail, authKey: rejected.authKey },
        });
        expect(login.status()).toBe(401);
        await snap("rejected");
      });
    } finally {
      await member.context.close();
    }
  });

  test("02 Add a user: the temporary password is shown once, and the new user must change it before anything else", async ({
    page,
    browser,
    snap,
    expectAccessible,
  }, testInfo) => {
    const users = new UsersPage(page);
    const email = uniqueEmail("added");
    const newPassword = "my own long password";
    const member = await newActor(browser, testInfo, "member");
    let temporary = "";

    try {
      await test.step("The SuperAdmin adds a user and sees a 16-character temporary password", async () => {
        await signInAsAdmin(page);
        await users.open();
        await snap("add-user-before");
        temporary = await users.addUser(email);
        expect(temporary).toMatch(/^[A-Za-z0-9]{16}$/);
        await expect(users.temporaryBanner).toContainText(email);
        await expect(users.temporaryBanner).toContainText("Shown once.");
        await expect(users.status(email)).toHaveText("Active");
        await snap("temporary-password-shown");
        await expectAccessible(page);
      });

      await test.step("Once dismissed, it is gone for good — also after a reload", async () => {
        await users.done.click();
        await expect(users.temporaryPassword).toHaveCount(0);
        await page.reload();
        await expect(users.row(email)).toBeVisible();
        await expect(page.getByText(temporary)).toHaveCount(0);
        await snap("temporary-password-gone");
      });

      await test.step("The new user signs in with it and must choose a password first", async () => {
        const owner = new OwnerPage(member.page);
        await new AuthPage(member.page).signIn(email, temporary);
        await expect(owner.changePasswordHeading).toBeVisible({ timeout: 20_000 });
        await owner.goto("/");
        await expect(owner.changePasswordHeading).toBeVisible();
        await expect(owner.vaultsHeading).toHaveCount(0);
        await snapPage(member.page, testInfo, 10, "forced-change");
        await owner.currentPassword.fill(temporary);
        await owner.newPassword.fill(newPassword);
        await owner.repeatNewPassword.fill(newPassword);
        await owner.changePassword.click();
        await expect(owner.vaultsHeading).toBeVisible({ timeout: 20_000 });
        expect(await owner.storedAccountKey()).toMatchObject({ present: true, extractable: false });
        await snapPage(member.page, testInfo, 11, "after-change");
      });

      await test.step("The temporary password no longer works; the new one does", async () => {
        const auth = new AuthPage(member.page);
        await new OwnerPage(member.page).signOutAndWait();
        await auth.signIn(email, temporary);
        await expect(auth.error).toHaveText(UNIFORM, { timeout: 20_000 });
        await auth.fillSignIn(email, newPassword);
        await auth.submitSignIn.click();
        await expect(new OwnerPage(member.page).vaultsHeading).toBeVisible({ timeout: 20_000 });
      });
    } finally {
      await member.context.close();
    }
  });

  test("03 Resetting a password says the vaults are deleted, signs the user out everywhere, and gives a new temporary password", async ({
    page,
    browser,
    newApi,
    snap,
  }, testInfo) => {
    const users = new UsersPage(page);
    const email = uniqueEmail("reset");
    const member = await newActor(browser, testInfo, "member");
    const owner = new OwnerPage(member.page);
    const admin: AdminApi = await adminApi(browser, await newApi());

    try {
      await test.step("An approved user is signed in", async () => {
        await registerPending(member.page, email);
        await admin.approve(email);
        await member.page.reload();
        await expect(owner.vaultsHeading).toBeVisible({ timeout: 15_000 });
      });

      await test.step("The confirmation states that the vaults are deleted", async () => {
        await signInAsAdmin(page);
        await users.open();
        await users.action("Reset password", email).click();
        await expect(users.dialog).toContainText(
          "Their current vaults can't be recovered and are deleted.",
        );
        await snap("reset-confirmation");
      });

      let temporary = "";
      await test.step("Confirming shows a new temporary password once", async () => {
        await users.confirm("Reset and delete vaults");
        await users.temporaryPassword.waitFor({ timeout: 20_000 });
        temporary = (await users.temporaryPassword.textContent()) ?? "";
        expect(temporary).toMatch(/^[A-Za-z0-9]{16}$/);
        await expect(users.temporaryBanner).toContainText("Their existing vaults were deleted.");
        await snap("reset-temporary-password");
      });

      await test.step("The user's session ended; the old password is refused, the temporary one forces a change", async () => {
        expect((await owner.fetchJson("/api/v1/auth/me")).status).toBe(401);
        const auth = new AuthPage(member.page);
        await auth.signIn(email, PASSWORD);
        await expect(auth.error).toHaveText(UNIFORM, { timeout: 20_000 });
        await auth.fillSignIn(email, temporary);
        await auth.submitSignIn.click();
        await expect(owner.changePasswordHeading).toBeVisible({ timeout: 20_000 });
        await snapPage(member.page, testInfo, 10, "after-reset-sign-in");
      });
    } finally {
      await member.context.close();
    }
  });

  test("04 A user made SuperAdmin gains the administration links on their next load", async ({
    page,
    browser,
    newApi,
    snap,
  }, testInfo) => {
    const users = new UsersPage(page);
    const email = uniqueEmail("promoted");
    const member = await newActor(browser, testInfo, "member");
    const memberUsers = new UsersPage(member.page);
    const admin = await adminApi(browser, await newApi());

    try {
      await test.step("A standard member sees only Vaults", async () => {
        await registerPending(member.page, email);
        await admin.approve(email);
        await member.page.reload();
        await expect(new OwnerPage(member.page).vaultsHeading).toBeVisible({ timeout: 15_000 });
        await expect(memberUsers.usersLink).toHaveCount(0);
        await expect(memberUsers.settingsLink).toHaveCount(0);
        await snapPage(member.page, testInfo, 10, "standard-header");
      });

      await test.step("The SuperAdmin changes the role", async () => {
        await signInAsAdmin(page);
        await users.open();
        await users.role(email).selectOption("SuperAdmin");
        await expect(users.notice(`${email} was updated.`)).toBeVisible();
        await expect(users.role(email)).toHaveValue("SuperAdmin");
        await snap("role-changed");
      });

      await test.step("On the next load the member has Users and Settings, and the pages open", async () => {
        await member.page.reload();
        await expect(memberUsers.usersLink).toBeVisible();
        await expect(memberUsers.settingsLink).toBeVisible();
        await memberUsers.usersLink.click();
        await expect(memberUsers.heading).toBeVisible();
        await snapPage(member.page, testInfo, 11, "promoted-header");
      });

      await test.step("Back to Standard: the links go again on the next load", async () => {
        await admin.update(email, { role: "Standard" });
        await member.page.reload();
        await expect(new OwnerPage(member.page).vaultsHeading).toBeVisible();
        await expect(memberUsers.usersLink).toHaveCount(0);
        expect(member.page.url()).not.toContain("/users");
      });
    } finally {
      await member.context.close();
    }
  });

  test("05 Disabling a signed-in user refuses their next request, and enabling lets them back in", async ({
    page,
    browser,
    newApi,
    snap,
  }, testInfo) => {
    const users = new UsersPage(page);
    const email = uniqueEmail("disabled");
    const member = await newActor(browser, testInfo, "member");
    const owner = new OwnerPage(member.page);
    const admin = await adminApi(browser, await newApi());

    try {
      await test.step("An approved user is signed in", async () => {
        await registerPending(member.page, email);
        await admin.approve(email);
        await member.page.reload();
        await expect(owner.vaultsHeading).toBeVisible({ timeout: 15_000 });
      });

      await test.step("The SuperAdmin disables the account", async () => {
        await signInAsAdmin(page);
        await users.open();
        await users.action("Disable", email).click();
        await expect(users.status(email)).toHaveText("Disabled");
        await expect(users.action("Enable", email)).toBeVisible();
        await snap("disabled");
      });

      await test.step("The user's next request is refused and they land on sign in", async () => {
        expect((await owner.fetchJson("/api/v1/auth/me")).status).toBe(401);
        await member.page.reload();
        const auth = new AuthPage(member.page);
        await expect(auth.submitSignIn).toBeVisible();
        await auth.signIn(email, PASSWORD);
        await expect(auth.error).toHaveText(UNIFORM, { timeout: 20_000 });
        await snapPage(member.page, testInfo, 10, "disabled-refused");
      });

      await test.step("Enabled again, the same password signs in", async () => {
        await users.action("Enable", email).click();
        await expect(users.status(email)).toHaveText("Active");
        const auth = new AuthPage(member.page);
        await auth.fillSignIn(email, PASSWORD);
        await auth.submitSignIn.click();
        await expect(owner.vaultsHeading).toBeVisible({ timeout: 20_000 });
      });
    } finally {
      await member.context.close();
    }
  });

  test("06 A standard member sees no administration link, and typed administration addresses and calls are refused", async ({
    page,
    browser,
    newApi,
    snap,
  }) => {
    const owner = new OwnerPage(page);
    const users = new UsersPage(page);
    const email = uniqueEmail("standard");
    const admin = await adminApi(browser, await newApi());

    await test.step("A standard member signs in", async () => {
      await registerPending(page, email);
      await admin.approve(email);
      await page.reload();
      await expect(owner.vaultsHeading).toBeVisible({ timeout: 15_000 });
    });

    await test.step("The header has Vaults only", async () => {
      await expect(page.getByRole("navigation", { name: "Main" }).getByRole("link")).toHaveText([
        "Vaults",
      ]);
      await expect(users.usersLink).toHaveCount(0);
      await expect(users.settingsLink).toHaveCount(0);
      await snap("standard-header");
    });

    await test.step("Typing /users or /settings lands on the vault list", async () => {
      for (const target of ["/users", "/settings"]) {
        await owner.goto(target);
        await expect(owner.vaultsHeading).toBeVisible();
        await expect(page).toHaveURL(/\/$/);
      }
      await snap("typed-admin-address");
    });

    await test.step("The administration answers 403 to the member's own session", async () => {
      const statuses = await page.evaluate(async () => {
        const calls: [string, string, unknown?][] = [
          ["GET", "/api/v1/admin/users"],
          ["GET", "/api/v1/admin/settings"],
          ["POST", "/api/v1/admin/users", { email: "x@example.test", role: "SuperAdmin" }],
          ["PUT", "/api/v1/admin/settings", {}],
        ];
        const out: number[] = [];
        for (const [method, url, body] of calls) {
          const response = await fetch(url, {
            method,
            headers: { "X-Zara-Csrf": "1", "Content-Type": "application/json" },
            body: body === undefined ? undefined : JSON.stringify(body),
          });
          out.push(response.status);
        }
        return out;
      });
      expect(statuses).toEqual([403, 403, 403, 403]);
    });
  });

  test("07 Both administration pages work with the keyboard alone and pass the accessibility checks", async ({
    page,
    newApi,
    snap,
    expectAccessible,
  }) => {
    const users = new UsersPage(page);
    const settings = new SettingsPage(page);
    const email = uniqueEmail("keyboard-added");
    const waiting = uniqueEmail("keyboard-waiting");
    const stranger = await newApi({ clientAddress: newClientAddress() });
    expect(
      (
        await stranger.post("/api/v1/auth/register", {
          headers: CSRF,
          data: apiRegistration(waiting).body,
        })
      ).status(),
    ).toBe(201);

    await test.step("Reach Users from the header with the keyboard", async () => {
      await signInAsAdmin(page);
      await tabTo(page, users.usersLink);
      await page.keyboard.press("Enter");
      await expect(users.heading).toBeVisible();
      await expect(users.row(waiting)).toBeVisible();
      await expectAccessible(page);
    });

    await test.step("Add a user with the keyboard", async () => {
      await tabTo(page, users.newEmail);
      await page.keyboard.type(email);
      await page.keyboard.press("Tab");
      await expect(users.newRole).toBeFocused();
      await page.keyboard.press("Tab");
      await expect(users.add).toBeFocused();
      await page.keyboard.press("Enter");
      await expect(users.temporaryPassword).toBeVisible({ timeout: 20_000 });
      await expectAccessible(page);
      await snap("keyboard-added");
      await tabTo(page, users.done, 10, "Shift+Tab");
      await page.keyboard.press("Enter");
      await expect(users.temporaryPassword).toHaveCount(0);
    });

    await test.step("Open a confirmation with the keyboard: Cancel has focus, Escape closes it", async () => {
      await tabTo(page, users.action("Reject", waiting), 200);
      await page.keyboard.press("Enter");
      await expect(users.dialog).toBeVisible();
      await expect(users.dialog.getByRole("button", { name: "Cancel" })).toBeFocused();
      await expectAccessible(page);
      await snap("keyboard-dialog");
      await page.keyboard.press("Escape");
      await expect(users.dialog).toBeHidden();
      await expect(users.row(waiting)).toBeVisible();
    });

    await test.step("Confirm with the keyboard", async () => {
      await tabTo(page, users.action("Reject", waiting), 200);
      await page.keyboard.press("Enter");
      await page.keyboard.press("Tab");
      await expect(users.dialog.getByRole("button", { name: "Reject", exact: true })).toBeFocused();
      await page.keyboard.press("Enter");
      await expect(users.row(waiting)).toHaveCount(0);
    });

    await test.step("Reach Settings with the keyboard and save it unchanged", async () => {
      await tabTo(page, users.settingsLink, 400);
      await page.keyboard.press("Enter");
      await expect(settings.heading).toBeVisible();
      await expect(settings.save).toBeEnabled();
      await expect(settings.cards).toHaveCount(4);
      await tabTo(page, settings.autoApprove);
      await tabTo(page, settings.textItem);
      await tabTo(page, settings.save);
      await page.keyboard.press("Enter");
      await expect(settings.saved).toBeVisible();
      await expectAccessible(page);
      await snap("keyboard-settings");
    });
  });

  test("08 No administration answer carries key material beyond what the acting browser sent, and no password travels", async ({
    page,
    browser,
    snap,
  }, testInfo) => {
    const users = new UsersPage(page);
    const email = uniqueEmail("zero-knowledge");
    const sent: string[] = [];
    const answers: { url: string; body: string }[] = [];
    const pending: Promise<void>[] = [];
    page.on("request", (request: Request) => {
      if (request.url().includes("/api/")) sent.push(request.postData() ?? "");
    });
    page.on("response", (response: Response) => {
      if (!response.url().includes("/api/v1/admin/")) return;
      pending.push(
        response
          .text()
          .then((body) => void answers.push({ url: response.url(), body }))
          .catch(() => undefined),
      );
    });
    const passwords: string[] = [];

    await test.step("The SuperAdmin adds a user and resets their password", async () => {
      await signInAsAdmin(page);
      await users.open();
      passwords.push(await users.addUser(email));
      await users.done.click();
      await users.action("Reset password", email).click();
      await users.confirm("Reset and delete vaults");
      await users.temporaryPassword.waitFor({ timeout: 20_000 });
      passwords.push((await users.temporaryPassword.textContent()) ?? "");
      await snap("after-create-and-reset");
      await Promise.all(pending);
    });

    await test.step("The browser sent key material, never a password", async () => {
      const keyBodies = sent.filter((b) => b.includes('"wrappedAccountKey"'));
      expect(keyBodies.length).toBe(2);
      for (const password of passwords) {
        const encodings = [
          password,
          Buffer.from(password).toString("base64"),
          Buffer.from(password).toString("base64url"),
          Buffer.from(password).toString("hex"),
        ];
        for (const body of sent) for (const e of encodings) expect(body).not.toContain(e);
      }
      for (const body of keyBodies) expect(Object.keys(JSON.parse(body))).not.toContain("password");
    });

    await test.step("No administration answer contains key material or a password", async () => {
      const sentValues = sent
        .filter((b) => b.includes('"authKey"'))
        .flatMap((b) => {
          const parsed = JSON.parse(b) as Record<string, string | undefined>;
          return [parsed.authKey, parsed.kdfSalt, parsed.wrappedAccountKey];
        })
        .filter((value): value is string => typeof value === "string");
      expect(answers.length).toBeGreaterThan(3);
      for (const { url, body } of answers) {
        for (const field of ["authKey", "authHash", "kdfSalt", "kdfParams", "wrappedAccountKey"]) {
          expect(body, url).not.toContain(field);
        }
        for (const value of [...sentValues, ...passwords]) expect(body, url).not.toContain(value);
      }
      await testInfo.attach("admin-answers", {
        body: JSON.stringify(answers, null, 2),
        contentType: "application/json",
      });
    });

    await test.step("The server stores neither temporary password", async () => {
      expect(
        await columnsContaining({ text: passwords, bytes: passwords.map((p) => Buffer.from(p)) }),
      ).toEqual([]);
    });
  });
});
