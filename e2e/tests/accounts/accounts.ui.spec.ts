import { mkdtemp, rm } from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import { chromium, type Request } from "@playwright/test";
import * as allure from "allure-js-commons";
import { PASSWORD, uniqueEmail } from "../../helpers/accounts";
import { BASE_URL, RUN_DIR, slug } from "../../helpers/artifacts";
import { adminApi } from "../../helpers/admin";
import { columnsContaining, setAccountState } from "../../helpers/db";
import { expect, snapPage, test } from "../../fixtures/test";
import { AuthPage } from "../../pages/AuthPage";
import { OwnerPage } from "../../pages/OwnerPage";

const UNIFORM = "The email or password is incorrect.";

test.describe("Accounts — registration, sign-in and sessions @ui", () => {
  test.beforeEach(async () => {
    await allure.epic("Scenarios");
    await allure.feature("Accounts");
  });

  test("02 A second registration waits for approval, signing in again shows the same wait, and no vault page opens", async ({
    page,
    snap,
    expectAccessible,
  }) => {
    const auth = new AuthPage(page);
    const owner = new OwnerPage(page);
    const email = uniqueEmail("pending");
    // Exactly the shortest accepted password (8 characters).
    const shortest = "8-chars!";
    const registrations: string[] = [];
    page.on("request", (request) => {
      if (request.url().endsWith("/api/v1/auth/register")) registrations.push(request.url());
    });

    await test.step("A 7-character password is refused on the device", async () => {
      await auth.open("register");
      await expect(auth.password).toHaveAttribute("minlength", "8");
      // Without the browser's own check, the application's check must refuse it.
      await auth.password.evaluate((input) => input.removeAttribute("minlength"));
      await auth.fillRegistration(email, shortest.slice(0, 7));
      await snap("register-short-password-before");
      await auth.submitRegister.click();
      await expect(auth.error).toHaveText("Use at least 8 characters.");
      expect(registrations).toEqual([]);
      await snap("register-short-password-after");
    });

    await test.step("Register a second account with 8 characters", async () => {
      await auth.open("register");
      await auth.fillRegistration(email, shortest);
      await snap("register-second-account-before");
      await auth.submitRegister.click();
      await expect(owner.pendingHeading).toBeVisible({ timeout: 15_000 });
      await expect(owner.pendingText).toContainText(email);
      expect(registrations).toHaveLength(1);
      await snap("register-second-account-after");
      await expectAccessible(page);
    });

    await test.step("Go back and sign in again: the same waiting screen", async () => {
      await owner.backToSignIn.click();
      await expect(auth.submitSignIn).toBeVisible();
      await auth.fillSignIn(email, shortest);
      await snap("sign-in-pending-before");
      await auth.submitSignIn.click();
      await expect(owner.pendingHeading).toBeVisible({ timeout: 15_000 });
      await snap("sign-in-pending-after");
    });

    await test.step("No vault page opens, by address or through the service", async () => {
      for (const target of ["/", "/vaults/some-vault"]) {
        await owner.goto(target);
        await expect(owner.pendingHeading).toBeVisible();
        await expect(owner.vaultsHeading).toHaveCount(0);
      }
      const me = await owner.fetchJson("/api/v1/auth/me");
      expect(me.body.data).toMatchObject({
        account: { status: "pending", role: "Standard", permissions: [] },
      });
      expect((await owner.fetchJson("/api/v1/admin/users")).status).toBe(403);
      await snap("pending-by-address");
    });
  });

  test("03 Wrong password, unknown email and a disabled account are refused with the same message", async ({
    page,
    browser,
    newApi,
    snap,
  }) => {
    const auth = new AuthPage(page);
    const owner = new OwnerPage(page);
    const email = uniqueEmail("refused");

    await test.step("Register an account and return to sign in", async () => {
      await auth.register(email, PASSWORD);
      await expect(owner.pendingHeading).toBeVisible({ timeout: 15_000 });
      await owner.backToSignIn.click();
      await expect(auth.submitSignIn).toBeVisible();
    });

    const messages: string[] = [];
    const attempt = async (label: string, who: string, password: string) => {
      await auth.fillSignIn(who, password);
      await snap(`${label}-before`);
      await auth.submitSignIn.click();
      await expect(auth.error).not.toBeEmpty({ timeout: 15_000 });
      messages.push((await auth.error.textContent()) ?? "");
      await snap(`${label}-after`);
    };

    await test.step("A wrong password is refused", async () => {
      await attempt("wrong-password", email, "not the right password");
    });

    await test.step("An unknown email is refused", async () => {
      await attempt("unknown-email", uniqueEmail("nobody"), PASSWORD);
    });

    await test.step("The right password does get in (so the next refusal is the disabled account)", async () => {
      await auth.fillSignIn(email, PASSWORD);
      await auth.submitSignIn.click();
      await expect(owner.pendingHeading).toBeVisible({ timeout: 15_000 });
      await owner.backToSignIn.click();
      await expect(auth.submitSignIn).toBeVisible();
    });

    await test.step("A disabled account is refused, even with the right password", async () => {
      // Approved, then disabled, through the administration.
      const admin = await adminApi(browser, await newApi());
      await admin.approve(email);
      await admin.update(email, { status: "disabled" });
      await attempt("disabled-account", email, PASSWORD);
    });

    await test.step("All three refusals read the same", async () => {
      expect(messages).toEqual([UNIFORM, UNIFORM, UNIFORM]);
    });
  });

  test("04 The owner stays signed in and unlocked across a reload and a browser restart, and signing out removes the stored key", async ({
    clientAddress,
    browser,
    newApi,
  }, testInfo) => {
    const email = uniqueEmail("owner");
    const profile = await mkdtemp(path.join(os.tmpdir(), "zara-profile-"));
    const options = {
      baseURL: BASE_URL,
      extraHTTPHeaders: { "X-Forwarded-For": clientAddress },
      recordVideo: { dir: path.join(RUN_DIR, "videos", slug(testInfo.title)) },
    };
    let shot = 0;

    let context = await chromium.launchPersistentContext(profile, options);
    try {
      let page = context.pages()[0] ?? (await context.newPage());
      let owner = new OwnerPage(page);

      await test.step("Register, and be approved", async () => {
        await new AuthPage(page).register(email, PASSWORD);
        await expect(owner.pendingHeading).toBeVisible({ timeout: 15_000 });
        await (await adminApi(browser, await newApi())).approve(email);
        await page.reload();
        await expect(owner.vaultsHeading).toBeVisible();
        await snapPage(page, testInfo, ++shot, "approved-owner");
      });

      await test.step("The account key is stored, and its bytes cannot be read", async () => {
        expect(await owner.storedAccountKey()).toEqual({
          present: true,
          extractable: false,
          usages: ["encrypt", "unwrapKey", "wrapKey"],
        });
      });

      await test.step("A reload keeps the owner signed in and unlocked", async () => {
        await snapPage(page, testInfo, ++shot, "reload-before");
        await page.reload();
        await expect(owner.vaultsHeading).toBeVisible();
        await expect(owner.accountEmail).toHaveText(email);
        expect((await owner.storedAccountKey()).present).toBe(true);
        await snapPage(page, testInfo, ++shot, "reload-after");
      });

      await test.step("A full browser restart keeps the owner signed in and unlocked", async () => {
        await context.close();
        context = await chromium.launchPersistentContext(profile, options);
        page = context.pages()[0] ?? (await context.newPage());
        owner = new OwnerPage(page);
        await owner.goto("/");
        await expect(owner.vaultsHeading).toBeVisible();
        await expect(owner.accountEmail).toHaveText(email);
        expect(await owner.storedAccountKey()).toMatchObject({ present: true, extractable: false });
        await snapPage(page, testInfo, ++shot, "after-browser-restart");
      });

      await test.step("Signing out removes the stored key and the session", async () => {
        await snapPage(page, testInfo, ++shot, "sign-out-before");
        await owner.signOut.click();
        await expect(new AuthPage(page).submitSignIn).toBeVisible();
        expect(await owner.storedAccountKey()).toEqual({ present: false });
        await page.reload();
        await expect(new AuthPage(page).submitSignIn).toBeVisible();
        expect((await owner.fetchJson("/api/v1/auth/me")).status).toBe(401);
        await snapPage(page, testInfo, ++shot, "sign-out-after");
      });
    } finally {
      await context.close();
      await rm(profile, { recursive: true, force: true });
    }
  });

  test("05 Both forms can be completed with the keyboard alone, and every screen passes the accessibility checks", async ({
    page,
    snap,
    expectAccessible,
  }) => {
    const auth = new AuthPage(page);
    const owner = new OwnerPage(page);
    const email = uniqueEmail("keyboard");

    await test.step("The sign-in screen passes the accessibility checks", async () => {
      await auth.open("signIn");
      await expectAccessible(page);
    });

    await test.step("Register with the keyboard alone", async () => {
      await page.keyboard.press("Tab");
      await expect(auth.signInTab).toBeFocused();
      await page.keyboard.press("ArrowRight");
      await expect(auth.registerTab).toBeFocused();
      await expect(auth.repeat).toBeVisible();
      await expectAccessible(page);
      await page.keyboard.press("Tab");
      await expect(auth.email).toBeFocused();
      await page.keyboard.type(email);
      await page.keyboard.press("Tab");
      await page.keyboard.type(PASSWORD);
      await page.keyboard.press("Tab");
      await page.keyboard.type(PASSWORD);
      await snap("keyboard-register-before");
      await page.keyboard.press("Enter");
      await expect(owner.pendingHeading).toBeVisible({ timeout: 15_000 });
      await snap("keyboard-register-after");
      await expectAccessible(page);
    });

    await test.step("Go back and sign in with the keyboard alone", async () => {
      await owner.backToSignIn.focus();
      await page.keyboard.press("Enter");
      await expect(auth.submitSignIn).toBeVisible();
      await page.keyboard.press("Tab");
      await expect(auth.signInTab).toBeFocused();
      await page.keyboard.press("Tab");
      await expect(auth.email).toBeFocused();
      await page.keyboard.type(email);
      await page.keyboard.press("Tab");
      await page.keyboard.type(PASSWORD);
      await snap("keyboard-sign-in-before");
      await page.keyboard.press("Enter");
      await expect(owner.pendingHeading).toBeVisible({ timeout: 15_000 });
      await snap("keyboard-sign-in-after");
    });
  });

  test("06 An account told to change its password does so before anything else, and keeps its keys", async ({
    page,
    browser,
    newApi,
    snap,
    expectAccessible,
  }) => {
    const auth = new AuthPage(page);
    const owner = new OwnerPage(page);
    const email = uniqueEmail("temporary");
    const next = "a brand new passphrase";

    await test.step("An account flagged to change its password is held on that step", async () => {
      await auth.register(email, PASSWORD);
      await expect(owner.pendingHeading).toBeVisible({ timeout: 15_000 });
      // Approved through the administration; only the flag is set in the database, because no
      // administration action forces a password change while keeping the keys (a reset replaces
      // them), and keeping them is this scenario's point.
      await (await adminApi(browser, await newApi())).approve(email);
      await setAccountState(email, { mustChangePassword: true });
      await page.reload();
      await expect(owner.changePasswordHeading).toBeVisible();
      await owner.goto("/");
      await expect(owner.changePasswordHeading).toBeVisible();
      await expect(owner.vaultsHeading).toHaveCount(0);
      await expectAccessible(page);
    });

    await test.step("Change the password with the keyboard", async () => {
      await owner.currentPassword.focus();
      await page.keyboard.type(PASSWORD);
      await page.keyboard.press("Tab");
      await page.keyboard.type(next);
      await page.keyboard.press("Tab");
      await page.keyboard.type(next);
      await snap("change-password-before");
      await page.keyboard.press("Enter");
      await expect(owner.vaultsHeading).toBeVisible({ timeout: 15_000 });
      await snap("change-password-after");
      expect((await owner.storedAccountKey()).present).toBe(true);
    });

    await test.step("The new password opens the account; the old one no longer does", async () => {
      await owner.signOut.click();
      await auth.fillSignIn(email, PASSWORD);
      await auth.submitSignIn.click();
      await expect(auth.error).toHaveText(UNIFORM, { timeout: 15_000 });
      await auth.fillSignIn(email, next);
      await auth.submitSignIn.click();
      await expect(owner.vaultsHeading).toBeVisible({ timeout: 15_000 });
      expect((await owner.storedAccountKey()).present).toBe(true);
      await snap("signed-in-with-new-password");
    });
  });

  test("07 Typed passwords never leave the browser, and the server keeps no copy of the auth key", async ({
    page,
    snap,
  }) => {
    const auth = new AuthPage(page);
    const owner = new OwnerPage(page);
    const email = uniqueEmail("secret");
    const password = "a password that must stay home";
    const sent: { url: string; body: string }[] = [];
    page.on("request", (request: Request) => {
      if (request.url().includes("/api/"))
        sent.push({ url: request.url(), body: request.postData() ?? "" });
    });
    const encodings = (value: string) => [
      value,
      Buffer.from(value).toString("base64"),
      Buffer.from(value).toString("base64url"),
      Buffer.from(value).toString("hex"),
      encodeURIComponent(value),
    ];

    let authKey = "";
    await test.step("Register and sign in through the forms", async () => {
      await auth.register(email, password);
      await expect(owner.pendingHeading).toBeVisible({ timeout: 15_000 });
      await owner.backToSignIn.click();
      await auth.fillSignIn(email, password);
      await snap("sign-in-before");
      await auth.submitSignIn.click();
      await expect(owner.pendingHeading).toBeVisible({ timeout: 15_000 });
      await snap("sign-in-after");
    });

    await test.step("No request carries the password in any encoding", async () => {
      const register = sent.find((r) => r.url.endsWith("/api/v1/auth/register"));
      const login = sent.find((r) => r.url.endsWith("/api/v1/auth/login"));
      expect(register, "register request seen").toBeTruthy();
      expect(login, "login request seen").toBeTruthy();
      for (const request of sent) {
        for (const form of encodings(password)) expect(request.body).not.toContain(form);
      }
      const registerBody = JSON.parse(register!.body) as Record<string, unknown>;
      expect(Object.keys(registerBody).sort()).toEqual([
        "authKey",
        "email",
        "kdfParams",
        "kdfSalt",
        "wrappedAccountKey",
      ]);
      authKey = String(registerBody.authKey);
      expect(JSON.parse(login!.body)).toEqual({ email, authKey });
    });

    await test.step("No stored value equals the auth key or the password", async () => {
      const raw = Buffer.from(authKey, "base64url");
      const hits = await columnsContaining({
        text: [authKey, raw.toString("base64"), raw.toString("hex"), ...encodings(password)],
        bytes: [raw, Buffer.from(password)],
      });
      expect(hits).toEqual([]);
    });
  });
});
