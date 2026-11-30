import { mkdtemp, rm } from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import { chromium, type Locator, type Page, type Request } from "@playwright/test";
import * as allure from "allure-js-commons";
import { ADMIN } from "../../helpers/accounts";
import { adminApi, newActor, type AdminApi } from "../../helpers/admin";
import { BASE_URL, RUN_DIR, slug } from "../../helpers/artifacts";
import {
  SIMULATOR_CLIENT_ID,
  SIMULATOR_CLIENT_SECRET,
  SIMULATOR_URL,
  addSimulatorProvider,
  disableProvider,
  providerName,
  signInAtSimulator,
  simulatedIdentity,
  type Provider,
} from "../../helpers/sso";
import { expect, snapPage, test } from "../../fixtures/test";
import { AuthPage } from "../../pages/AuthPage";
import { OwnerPage } from "../../pages/OwnerPage";
import { PassphrasePage } from "../../pages/PassphrasePage";
import { SettingsPage } from "../../pages/SettingsPage";
import { VaultPage } from "../../pages/VaultPage";

// Single sign-on against the dev-only OIDC simulator, through the screens: the provider in
// Settings, the button on the sign-in screen, the waiting screen, the encryption passphrase.

const PASSPHRASE = "a passphrase only I know";

async function tabTo(page: Page, target: Locator, max = 40): Promise<void> {
  for (let i = 0; i < max; i++) {
    if (await target.evaluate((el) => el === document.activeElement)) return;
    await page.keyboard.press("Tab");
  }
  throw new Error("target never received focus with Tab");
}

/** Records every request the page sends, to prove a secret never travels. */
function recordRequests(page: Page): Request[] {
  const requests: Request[] = [];
  page.on("request", (request) => requests.push(request));
  return requests;
}

function carrying(requests: Request[], secret: string): string[] {
  return requests
    .filter((r) => r.url().includes(secret) || (r.postData() ?? "").includes(secret))
    .map((r) => `${r.method()} ${r.url()}`);
}

/** Signs in with the provider's button and the simulator's page; lands back on the app. */
async function ssoSignIn(
  page: Page,
  provider: Provider,
  identity: { subject: string; email: string },
) {
  const auth = new AuthPage(page);
  await auth.open();
  await auth.ssoButton(provider.name).click();
  await page.waitForURL(`${SIMULATOR_URL}/**`);
  await signInAtSimulator(page, identity);
  await page.waitForURL(`${BASE_URL}/**`);
}

/** A new SSO account through the screens: signed in, approved, passphrase set, one vault. */
async function ssoOwnerWithVault(page: Page, admin: AdminApi, provider: Provider) {
  const identity = simulatedIdentity("owner");
  await ssoSignIn(page, provider, identity);
  await expect(new OwnerPage(page).pendingHeading).toBeVisible({ timeout: 15_000 });
  await admin.approve(identity.email);
  await page.reload();
  const passphrase = new PassphrasePage(page);
  await expect(passphrase.setHeading).toBeVisible({ timeout: 15_000 });
  await passphrase.passphrase.fill(PASSPHRASE);
  await passphrase.repeat.fill(PASSPHRASE);
  await passphrase.set.click();
  const vaults = new VaultPage(page);
  await expect(new OwnerPage(page).vaultsHeading).toBeVisible({ timeout: 20_000 });
  await vaults.create();
  return identity;
}

test.describe("Single sign-on — provider, sign-in and passphrase @ui", () => {
  test.beforeEach(async () => {
    await allure.epic("Scenarios");
    await allure.feature("Single sign-on");
  });

  test("01 A SuperAdmin adds the simulator in Settings, its button appears on the sign-in screen, and disabling it removes the button", async ({
    page,
    browser,
    snap,
    expectAccessible,
  }, testInfo) => {
    const settings = new SettingsPage(page);
    const name = providerName("settings");

    await test.step("The SuperAdmin adds the simulator as a provider", async () => {
      await new AuthPage(page).signIn(ADMIN.email, ADMIN.password);
      await expect(new OwnerPage(page).vaultsHeading).toBeVisible({ timeout: 20_000 });
      await settings.open();
      await expect(settings.sso).toBeVisible();
      await expect(settings.ssoRedirectUri).toHaveText(`${BASE_URL}/api/v1/auth/oidc/callback`);
      await settings.ssoName.fill(name);
      await settings.ssoIssuer.fill(SIMULATOR_URL);
      await settings.ssoClientId.fill(SIMULATOR_CLIENT_ID);
      await settings.ssoClientSecret.fill(SIMULATOR_CLIENT_SECRET);
      await snap("provider-form");
      await settings.ssoAdd.click();
      await expect(settings.ssoStatus).toHaveText(`${name} added.`);
      await expect(settings.ssoSwitch(name)).toBeChecked();
      await expect(settings.ssoClientSecret).toHaveValue("");
      await expect(settings.sso).not.toContainText(SIMULATOR_CLIENT_SECRET);
      await snap("provider-added");
      await expectAccessible(page);
    });

    const visitor = await newActor(browser, testInfo, "visitor");
    try {
      const auth = new AuthPage(visitor.page);
      await test.step("A visitor sees the button on the sign-in screen", async () => {
        await auth.open();
        await expect(auth.ssoButton(name)).toBeVisible();
        await snapPage(visitor.page, testInfo, 1, "button-shown");
      });

      await test.step("Disabling the provider removes the button", async () => {
        await settings.ssoSwitch(name).click();
        await expect(settings.ssoStatus).toHaveText(`${name} saved.`);
        await expect(settings.ssoSwitch(name)).not.toBeChecked();
        await auth.open();
        await expect(auth.ssoButton(name)).toHaveCount(0);
        await snapPage(visitor.page, testInfo, 2, "button-gone");
      });
    } finally {
      await visitor.context.close();
    }
  });

  test("02 The first SSO sign-in of a new identity waits for approval, then sets a passphrase that never travels and creates a vault", async ({
    page,
    browser,
    api,
    snap,
    expectAccessible,
  }) => {
    const admin = await adminApi(browser, api);
    const provider = await addSimulatorProvider(admin, providerName("first"));
    const identity = simulatedIdentity("first");
    const requests = recordRequests(page);
    const owner = new OwnerPage(page);
    const passphrase = new PassphrasePage(page);

    try {
      await test.step("Sign in with the provider: the new account waits for approval", async () => {
        await ssoSignIn(page, provider, identity);
        await expect(owner.pendingHeading).toBeVisible({ timeout: 15_000 });
        await expect(owner.pendingText).toContainText(identity.email);
        await snap("pending");
        const me = await owner.fetchJson("/api/v1/auth/me");
        expect(me.body.data).toMatchObject({
          account: {
            authMethod: "oidc",
            status: "pending",
            role: "Standard",
            wrappedAccountKey: "",
          },
        });
      });

      await test.step("Once approved, the account asks for an encryption passphrase", async () => {
        await admin.approve(identity.email);
        await page.reload();
        await expect(passphrase.setHeading).toBeVisible({ timeout: 15_000 });
        await expect(passphrase.notice).toBeVisible();
        await snap("set-passphrase");
        await expectAccessible(page);
      });

      await test.step("A short or mismatched passphrase is refused on the device", async () => {
        const before = requests.length;
        await passphrase.passphrase.fill("short");
        await passphrase.repeat.fill("short");
        await passphrase.set.click();
        await expect(passphrase.setHeading).toBeVisible();
        await expect(passphrase.passphrase).toHaveAttribute("minlength", "12");
        await passphrase.passphrase.fill(PASSPHRASE);
        await passphrase.repeat.fill(`${PASSPHRASE}!`);
        await passphrase.set.click();
        await expect(passphrase.error).toHaveText("The two passphrases are different.");
        expect(requests.slice(before).filter((r) => r.url().includes("/auth/keys"))).toEqual([]);
      });

      await test.step("Set it and create a vault", async () => {
        await passphrase.repeat.fill(PASSPHRASE);
        await passphrase.set.click();
        await expect(owner.vaultsHeading).toBeVisible({ timeout: 20_000 });
        expect(await owner.storedAccountKey()).toMatchObject({ present: true, extractable: false });
        await new VaultPage(page).create();
        await snap("vault-created");
      });

      await test.step("The passphrase never appeared in any request", async () => {
        expect(carrying(requests, PASSPHRASE)).toEqual([]);
        expect(carrying(requests, encodeURIComponent(PASSPHRASE))).toEqual([]);
      });
    } finally {
      await disableProvider(admin, provider);
    }
  });

  test("03 The same identity in a fresh browser enters its passphrase once — a wrong one is caught on the device — sees its vault, and is not asked again after a restart", async ({
    page,
    browser,
    api,
    clientAddress,
  }, testInfo) => {
    const admin = await adminApi(browser, api);
    const provider = await addSimulatorProvider(admin, providerName("fresh"));
    const identity = await test.step("An SSO account with one vault, from a first browser", () =>
      ssoOwnerWithVault(page, admin, provider));

    const profile = await mkdtemp(path.join(os.tmpdir(), "zara-profile-"));
    const options = {
      baseURL: BASE_URL,
      locale: "en-GB",
      extraHTTPHeaders: { "X-Forwarded-For": clientAddress },
      recordVideo: { dir: path.join(RUN_DIR, "videos", slug(testInfo.title)) },
    };
    let shot = 0;
    let context = await chromium.launchPersistentContext(profile, options);
    try {
      let fresh = context.pages()[0] ?? (await context.newPage());
      const requests = recordRequests(fresh);
      const passphrase = new PassphrasePage(fresh);

      await test.step("Sign in with the provider in a fresh browser: the passphrase is asked", async () => {
        await ssoSignIn(fresh, provider, identity);
        await expect(passphrase.unlockHeading).toBeVisible({ timeout: 15_000 });
        await expect(passphrase.notice).toBeVisible();
        await expect(passphrase.repeat).toHaveCount(0);
        await snapPage(fresh, testInfo, ++shot, "unlock");
      });

      await test.step("A wrong passphrase is caught on the device, without a request", async () => {
        const before = requests.length;
        await passphrase.passphrase.fill("not the right passphrase");
        await passphrase.unlock.click();
        await expect(passphrase.error).toHaveText("The passphrase is incorrect.", {
          timeout: 15_000,
        });
        expect(requests.slice(before).filter((r) => r.url().includes("/api/"))).toEqual([]);
        await snapPage(fresh, testInfo, ++shot, "wrong-passphrase");
      });

      await test.step("The right passphrase opens the vault list and the vault", async () => {
        await passphrase.passphrase.fill(PASSPHRASE);
        await passphrase.unlock.click();
        const vaults = new VaultPage(fresh);
        await expect(vaults.rows).toHaveCount(1, { timeout: 20_000 });
        await vaults.rows.first().click();
        await expect(vaults.shareLink).toBeVisible({ timeout: 20_000 });
        await snapPage(fresh, testInfo, ++shot, "vault-open");
        expect(carrying(requests, PASSPHRASE)).toEqual([]);
        expect(carrying(requests, "not the right passphrase")).toEqual([]);
      });

      await test.step("After a browser restart the passphrase is not asked again", async () => {
        await context.close();
        context = await chromium.launchPersistentContext(profile, options);
        fresh = context.pages()[0] ?? (await context.newPage());
        await fresh.goto("/");
        await expect(new OwnerPage(fresh).vaultsHeading).toBeVisible({ timeout: 20_000 });
        await expect(new VaultPage(fresh).rows).toHaveCount(1);
        await expect(new PassphrasePage(fresh).unlockHeading).toHaveCount(0);
        await snapPage(fresh, testInfo, ++shot, "after-restart");
      });
    } finally {
      await context.close();
      await rm(profile, { recursive: true, force: true });
      await disableProvider(admin, provider);
    }
  });

  test("09 The sign-in button, the passphrase screen and the provider card work with the keyboard alone and pass an accessibility scan", async ({
    page,
    browser,
    api,
    snap,
    expectAccessible,
  }, testInfo) => {
    const admin = await adminApi(browser, api);
    const provider = await addSimulatorProvider(admin, providerName("keys"));
    const identity = simulatedIdentity("keys");
    const auth = new AuthPage(page);
    const passphrase = new PassphrasePage(page);

    try {
      await test.step("Reach the provider's button with Tab and press Enter", async () => {
        await auth.open();
        await expectAccessible(page);
        await tabTo(page, auth.ssoButton(provider.name));
        await snap("button-focused");
        await page.keyboard.press("Enter");
        await page.waitForURL(`${SIMULATOR_URL}/**`);
        await signInAtSimulator(page, identity);
        await expect(new OwnerPage(page).pendingHeading).toBeVisible({ timeout: 15_000 });
      });

      await test.step("Set the passphrase with the keyboard only", async () => {
        await admin.approve(identity.email);
        await page.reload();
        await expect(passphrase.setHeading).toBeVisible({ timeout: 15_000 });
        await expect(passphrase.passphrase).toBeFocused();
        await page.keyboard.type(PASSPHRASE);
        await page.keyboard.press("Tab");
        await expect(passphrase.repeat).toBeFocused();
        await page.keyboard.type(PASSPHRASE);
        await page.keyboard.press("Enter");
        await expect(new OwnerPage(page).vaultsHeading).toBeVisible({ timeout: 20_000 });
      });

      await test.step("The unlock screen in another browser: keyboard and scan", async () => {
        const other = await newActor(browser, testInfo, "unlock");
        try {
          await ssoSignIn(other.page, provider, identity);
          const unlock = new PassphrasePage(other.page);
          await expect(unlock.unlockHeading).toBeVisible({ timeout: 15_000 });
          await expectAccessible(other.page);
          await expect(unlock.passphrase).toBeFocused();
          await other.page.keyboard.type(PASSPHRASE);
          await other.page.keyboard.press("Enter");
          await expect(new OwnerPage(other.page).vaultsHeading).toBeVisible({ timeout: 20_000 });
          await snapPage(other.page, testInfo, 1, "unlocked-by-keyboard");
        } finally {
          await other.context.close();
        }
      });

      await test.step("The provider card: switch and fields reached with Tab, then scanned", async () => {
        const admin2 = await newActor(browser, testInfo, "admin");
        try {
          await new AuthPage(admin2.page).signIn(ADMIN.email, ADMIN.password);
          await expect(new OwnerPage(admin2.page).vaultsHeading).toBeVisible({ timeout: 20_000 });
          const settings = new SettingsPage(admin2.page);
          await settings.open();
          await expect(settings.ssoSwitch(provider.name)).toBeVisible();
          await expectAccessible(admin2.page);
          await tabTo(admin2.page, settings.ssoSwitch(provider.name), 400);
          await admin2.page.keyboard.press("Space");
          await expect(settings.ssoStatus).toHaveText(`${provider.name} saved.`);
          await expect(settings.ssoSwitch(provider.name)).not.toBeChecked();
          await expect(settings.ssoSwitch(provider.name)).toBeFocused();
          await tabTo(admin2.page, settings.ssoName, 400);
          await snapPage(admin2.page, testInfo, 2, "card-by-keyboard");
        } finally {
          await admin2.context.close();
        }
      });
    } finally {
      await disableProvider(admin, provider);
    }
  });
});
