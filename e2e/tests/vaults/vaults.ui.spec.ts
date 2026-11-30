import { mkdtemp, rm } from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import { randomBytes } from "node:crypto";
import { chromium, type Locator, type Page } from "@playwright/test";
import * as allure from "allure-js-commons";
import { PASSWORD } from "../../helpers/accounts";
import { BASE_URL, RUN_DIR, slug } from "../../helpers/artifacts";
import { newActor } from "../../helpers/admin";
import { columnsContaining, query } from "../../helpers/db";
import { browserOwner } from "../../helpers/vaults";
import { expect, snapPage, test } from "../../fixtures/test";
import { AuthPage } from "../../pages/AuthPage";
import { OwnerPage } from "../../pages/OwnerPage";
import { VaultPage } from "../../pages/VaultPage";

// The owner side of vaults, through the screens: creation with the link and the password, the
// editor and its saves, live updates between two tabs, expiry, deletion, keyboard use, and what
// the server can see.

// 8 letters and digits, with 1 to 3 single hyphens between them.
const LINK =
  /^http:\/\/localhost:5600\/v#(?=(?:-?[A-Za-z0-9]){8}$)[A-Za-z0-9]+(?:-[A-Za-z0-9]+){1,3}$/;
const PASSWORD_FORMAT = /^[A-Z0-9]{6}$/;
const HOUR = 3_600_000;

/** Presses Tab until `target` has focus — keyboard only — failing after `max` presses. */
async function tabTo(page: Page, target: Locator, max = 80): Promise<void> {
  for (let i = 0; i < max; i++) {
    if (await target.evaluate((el) => el === document.activeElement)) return;
    await page.keyboard.press("Tab");
  }
  throw new Error("target never received focus with Tab");
}

/** Calls the API from inside the page with its own session (writes carry the header). */
async function inPage(page: Page, method: string, url: string, body?: unknown) {
  return page.evaluate(
    async ({ method, url, body }) => {
      const response = await fetch(url, {
        method,
        credentials: "same-origin",
        headers: { "Content-Type": "application/json", "X-Zara-Csrf": "1" },
        body: body === undefined ? undefined : JSON.stringify(body),
      });
      return { status: response.status, body: (await response.json()) as Record<string, unknown> };
    },
    { method, url, body },
  );
}

test.describe("Vaults — the owner's vaults and live text @ui", () => {
  test.beforeEach(async () => {
    await allure.epic("Scenarios");
    await allure.feature("Vaults");
  });

  test("01 One click on New vault opens a vault with its short link and its 6-character password", async ({
    page,
    browser,
    newApi,
    snap,
    expectAccessible,
  }) => {
    const vaults = new VaultPage(page);
    await browserOwner(page, browser, newApi);

    await test.step("The empty list offers New vault", async () => {
      await expect(new OwnerPage(page).emptyVaults).toBeVisible();
      await snap("empty-list");
      await expectAccessible(page);
    });

    let link = "";
    let password = "";
    await test.step("One click creates the vault and opens it", async () => {
      await vaults.create();
      expect(page.url()).toMatch(/\/vaults\/[0-9a-f-]{36}$/);
      link = (await vaults.shareLink.textContent()) ?? "";
      password = (await vaults.sharePassword.textContent()) ?? "";
      expect(link).toMatch(LINK);
      expect(password).toMatch(PASSWORD_FORMAT);
      await expect(vaults.name).toHaveValue("Untitled vault");
      await expect(vaults.expiresIn).toHaveText(/Deleted in (4h 59m|5h 0m)/);
      // Draft 6 made Rotate live (one click, plan section 6.2).
      await expect(page.getByRole("button", { name: "Rotate" })).toBeEnabled();
      await snap("new-vault");
      await expectAccessible(page);
    });

    await test.step("The whole link can be read and typed, on a wide and on a narrow screen", async () => {
      const wide = page.viewportSize()!;
      await expect(vaults.shareLinkId).toHaveText(link.split("#")[1]);
      await expect(
        page.getByText("Type it exactly as shown, including capitals and hyphens."),
      ).toBeVisible();
      for (const size of [wide, { width: 768, height: 900 }, { width: 320, height: 640 }]) {
        await page.setViewportSize(size);
        await vaults.expectLinkInFull();
        await snap(`full-link-${size.width}`);
      }
      await expectAccessible(page);
      await page.setViewportSize(wide);
    });

    await test.step("The list shows it with its name, ID, item count and time left", async () => {
      await vaults.back.click();
      await expect(vaults.rows).toHaveCount(1);
      const row = vaults.rows.first();
      await expect(row.getByTestId("vault-name")).toHaveText("Untitled vault");
      await expect(row.getByTestId("vault-id")).toHaveText(link.split("#")[1]);
      await expect(row).toContainText("1 item");
      await expect(row).toContainText(/4h 59m|5h 0m/);
      await snap("list-with-vault");
      await expectAccessible(page);
    });
  });

  test("02 Formatted text, the link and the password stay the same after a reload, a browser restart and on a second device", async ({
    clientAddress,
    browser,
    newApi,
  }, testInfo) => {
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
      let page = context.pages()[0] ?? (await context.newPage());
      let vaults = new VaultPage(page);
      const email = await browserOwner(page, browser, newApi);
      const vaultPath = await test.step("Create a vault and type formatted text", async () => {
        await vaults.create();
        const editor = vaults.editor(1);
        await editor.click();
        await vaults.tool(1, "Heading").click();
        await page.keyboard.type("Meeting notes");
        await page.keyboard.press("Enter");
        await page.keyboard.type("Plain then ");
        await vaults.tool(1, "Bold").click();
        await page.keyboard.type("bold words");
        await vaults.tool(1, "Bold").click();
        await page.keyboard.press("Enter");
        await vaults.tool(1, "Bulleted list").click();
        await page.keyboard.type("first point");
        await vaults.saved();
        await snapPage(page, testInfo, ++shot, "typed");
        return new URL(page.url()).pathname;
      });
      const link = (await vaults.shareLink.textContent()) ?? "";
      const password = (await vaults.sharePassword.textContent()) ?? "";

      const expectSame = async (label: string) => {
        const editor = vaults.editor(1);
        await expect(editor.locator("h2")).toHaveText("Meeting notes");
        await expect(editor.locator("strong")).toHaveText("bold words");
        await expect(editor.locator("ul li")).toHaveText("first point");
        await expect(vaults.shareLink).toHaveText(link);
        await expect(vaults.sharePassword).toHaveText(password);
        await snapPage(page, testInfo, ++shot, label);
      };

      await test.step("A reload shows the same text, link and password", async () => {
        await page.reload();
        await expectSame("after-reload");
      });

      await test.step("A browser restart shows them too", async () => {
        await context.close();
        context = await chromium.launchPersistentContext(profile, options);
        page = context.pages()[0] ?? (await context.newPage());
        vaults = new VaultPage(page);
        await page.goto(vaultPath);
        await expectSame("after-restart");
      });

      await test.step("Signing in on a second device shows them too", async () => {
        const device = await newActor(browser, testInfo, "second-device");
        try {
          await new AuthPage(device.page).signIn(email, PASSWORD);
          const second = new VaultPage(device.page);
          await expect(second.rows).toHaveCount(1, { timeout: 20_000 });
          await second.rows.first().click();
          const editor = second.editor(1);
          await expect(editor.locator("h2")).toHaveText("Meeting notes");
          await expect(editor.locator("strong")).toHaveText("bold words");
          await expect(second.shareLink).toHaveText(link);
          await expect(second.sharePassword).toHaveText(password);
          await snapPage(device.page, testInfo, ++shot, "second-device");
        } finally {
          await device.context.close();
        }
      });
    } finally {
      await context.close();
      await rm(profile, { recursive: true, force: true });
    }
  });

  test("03 Two tabs of the owner: typing, a new block and a new name in one appear in the other within a second", async ({
    page,
    browser,
    newApi,
    context,
  }, testInfo) => {
    const first = new VaultPage(page);
    await browserOwner(page, browser, newApi);
    await first.create();
    const other = await context.newPage();
    const second = new VaultPage(other);
    await other.goto(page.url());
    await expect(second.editor(1)).toBeVisible();
    // Give both streams time to open before measuring.
    await page.waitForTimeout(500);

    await test.step("Typing in the first tab appears in the second", async () => {
      await first.editor(1).click();
      await page.keyboard.type("Live from the first tab");
      const typed = Date.now();
      await expect(second.editor(1)).toHaveText("Live from the first tab", { timeout: 1_000 });
      testInfo.annotations.push({ type: "latency", description: `${Date.now() - typed} ms` });
      await snapPage(other, testInfo, 1, "second-tab-after-typing");
    });

    await test.step("A block added and a name changed in the second tab appear in the first", async () => {
      await second.addText.click();
      await expect(first.blocks).toHaveCount(2, { timeout: 1_000 });
      await second.name.fill("Renamed elsewhere");
      await expect(first.name).toHaveValue("Renamed elsewhere", { timeout: 1_500 });
      await second.editor(2).click();
      await other.keyboard.type("Second block");
      await expect(first.editor(2)).toHaveText("Second block", { timeout: 1_000 });
      await snapPage(page, testInfo, 2, "first-tab-after-changes");
    });
  });

  test("04 The expiry starts at 5 hours, can be changed again and again, and the API refuses anything beyond 7 days after creation", async ({
    page,
    browser,
    newApi,
    snap,
  }) => {
    const vaults = new VaultPage(page);
    await browserOwner(page, browser, newApi);
    const id = await vaults.create();

    await test.step("Default: deleted in 5 hours", async () => {
      await expect(vaults.expiresIn).toHaveText(/Deleted in (4h 59m|5h 0m)/);
    });

    await test.step("Change it three times", async () => {
      await vaults.expiry.selectOption({ label: "In 1 day" });
      await expect(vaults.expiresIn).toHaveText(/Deleted in (23h 59m|1d 0h)/);
      await vaults.expiry.selectOption({ label: "In 1 hour" });
      await expect(vaults.expiresIn).toHaveText(/Deleted in (59m \d+s|1h 0m)/);
      await vaults.expiry.selectOption({ index: 6 });
      await expect(vaults.expiresIn).toHaveText(/Deleted in (6d 23h|7d 0h)/);
      await snap("latest-expiry");
      await page.reload();
      await expect(vaults.expiresIn).toHaveText(/Deleted in (6d 23h|7d 0h)/);
    });

    await test.step("The API refuses an expiry beyond 7 days after creation", async () => {
      const { body } = await inPage(page, "GET", `/api/v1/vaults/${id}`);
      const vault = (body.data as { vault: { createdAt: string; encName: string } }).vault;
      const created = Date.parse(vault.createdAt);
      const late = await inPage(page, "PUT", `/api/v1/vaults/${id}`, {
        encName: vault.encName,
        expiresAt: new Date(created + 168 * HOUR + 60_000).toISOString(),
      });
      expect(late.status).toBe(422);
      expect(late.body).toMatchObject({
        code: "LIFETIME_TOO_LONG",
        message: "A vault can last at most 168 hours after its creation.",
        data: { limit: 168 },
      });
      const longer = await inPage(page, "POST", "/api/v1/vaults", {
        tag: randomBytes(16).toString("base64url"),
        encVaultId: randomBytes(36).toString("base64url"),
        encName: randomBytes(40).toString("base64url"),
        wrappedVkOwner: randomBytes(60).toString("base64url"),
        shareSalt: randomBytes(16).toString("base64url"),
        verifier: randomBytes(32).toString("base64url"),
        wrappedVkShare: randomBytes(60).toString("base64url"),
        encPassword: randomBytes(34).toString("base64url"),
        expiresInHours: 169,
      });
      expect(longer.status).toBe(422);
      expect(longer.body).toMatchObject({ code: "LIFETIME_TOO_LONG", data: { limit: 168 } });
      const [row] = await query<{ ok: boolean }>(
        "SELECT expires_at <= created_at + interval '168 hours' AS ok FROM vaults WHERE id = $1",
        [id],
      );
      expect(row.ok).toBe(true);
    });
  });

  test("05 Delete vault now removes it from the list and from the database", async ({
    page,
    browser,
    newApi,
    snap,
  }) => {
    const vaults = new VaultPage(page);
    await browserOwner(page, browser, newApi);
    const id = await vaults.create();
    await vaults.editor(1).click();
    await page.keyboard.type("to be deleted");
    await vaults.saved();

    await test.step("Confirm the deletion", async () => {
      await vaults.deleteVault.click();
      await expect(page.getByRole("dialog")).toBeVisible();
      await snap("confirm-delete");
      await vaults.confirmDelete.click();
      await expect(new OwnerPage(page).vaultsHeading).toBeVisible();
      await expect(vaults.rows).toHaveCount(0);
      await expect(new OwnerPage(page).emptyVaults).toBeVisible();
      await snap("after-delete");
    });

    await test.step("Nothing of it is left on the server", async () => {
      expect(await query("SELECT 1 FROM vaults WHERE id = $1", [id])).toHaveLength(0);
      expect(await query("SELECT 1 FROM vault_items WHERE vault_id = $1", [id])).toHaveLength(0);
      await page.goto(`/vaults/${id}`);
      await expect(vaults.unavailable).toBeVisible();
    });
  });

  test("06 Text and blocks can be edited, added, moved and removed with the keyboard alone, and the vault page passes the accessibility checks", async ({
    page,
    browser,
    newApi,
    snap,
    expectAccessible,
  }) => {
    const vaults = new VaultPage(page);
    await browserOwner(page, browser, newApi);

    await test.step("Create a vault with the keyboard", async () => {
      await tabTo(page, vaults.newVault);
      await page.keyboard.press("Enter");
      await expect(vaults.editor(1)).toBeVisible({ timeout: 30_000 });
    });

    await test.step("Type and format in the first block", async () => {
      await tabTo(page, vaults.tool(1, "Bold"));
      await page.keyboard.press("Enter");
      await expect(vaults.editor(1)).toBeFocused();
      await page.keyboard.type("Keyboard text");
      await vaults.saved();
      await expect(vaults.editor(1).locator("strong")).toHaveText("Keyboard text");
    });

    await test.step("Add a second block, move it up, then remove the other", async () => {
      await tabTo(page, vaults.addText);
      await page.keyboard.press("Enter");
      await expect(vaults.blocks).toHaveCount(2);
      await tabTo(page, vaults.editor(2));
      await page.keyboard.type("Second");
      await vaults.saved();
      await tabTo(page, page.getByRole("button", { name: "Move text block 2 up" }));
      await page.keyboard.press("Enter");
      await expect(vaults.editor(1)).toHaveText("Second");
      await expect(vaults.editor(2)).toHaveText("Keyboard text");
      await tabTo(page, page.getByRole("button", { name: "Remove text block 2" }));
      await page.keyboard.press("Enter");
      await expect(vaults.blocks).toHaveCount(1);
      await snap("keyboard-edited");
      await expectAccessible(page);
    });

    await test.step("The order and the remaining block are stored", async () => {
      await page.reload();
      await expect(vaults.blocks).toHaveCount(1);
      await expect(vaults.editor(1)).toHaveText("Second");
    });
  });

  test("07 Neither the database nor any request carries the text, the name, the vault ID or the password in clear", async ({
    page,
    browser,
    newApi,
  }) => {
    const vaults = new VaultPage(page);
    const sent: string[] = [];
    page.on("request", (request) => {
      sent.push(`${request.method()} ${request.url()}\n${request.postData() ?? ""}`);
    });
    await browserOwner(page, browser, newApi);
    const marker = randomBytes(6).toString("hex");
    const text = `confidential paragraph ${marker}`;
    const name = `Private name ${marker}`;

    await vaults.create();
    await vaults.name.fill(name);
    await vaults.editor(1).click();
    await page.keyboard.type(text);
    await vaults.saved();
    await page.waitForTimeout(600); // the debounced rename
    const vaultId = await vaults.vaultId();
    const bare = vaultId.replaceAll("-", "");
    const password = (await vaults.sharePassword.textContent()) ?? "";
    const secrets = [text, marker, name, vaultId, bare, password];

    await test.step("No request carries them", async () => {
      expect(sent.length).toBeGreaterThan(5);
      for (const secret of secrets) {
        expect(
          sent.filter((entry) => entry.includes(secret)),
          secret,
        ).toEqual([]);
      }
    });

    await test.step("The database holds none of them", async () => {
      const hits = await columnsContaining({
        text: secrets,
        bytes: secrets.map((s) => Buffer.from(s, "utf8")),
      });
      expect(hits).toEqual([]);
    });
  });
});
