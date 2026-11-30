import { mkdtemp, rm } from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import {
  chromium,
  type APIRequestContext,
  type Browser,
  type Locator,
  type Page,
} from "@playwright/test";
import * as allure from "allure-js-commons";
import { BASE_URL, RUN_DIR, slug } from "../../helpers/artifacts";
import { newActor } from "../../helpers/admin";
import { columnsContaining, query } from "../../helpers/db";
import { ApiViewer, failFromNewViewers, shareRow, vaultTag } from "../../helpers/sharing";
import { browserOwner } from "../../helpers/vaults";
import { expect, snapPage, test } from "../../fixtures/test";
import { VaultPage } from "../../pages/VaultPage";
import { ViewerPage } from "../../pages/ViewerPage";

// Sharing through the screens: the owner's link and password open the vault in a browser with no
// account; the viewer types the address by hand; live text; the password rules of plan 6.2 as the
// gate shows them; the owner's warning, automatic and manual rotation; reopening after a reload
// and a browser restart; what the server sees; keyboard use and accessibility.

type NewApi = (o?: { clientAddress?: string; baseURL?: string }) => Promise<APIRequestContext>;

interface SharedVault {
  vaults: VaultPage;
  serverId: string;
  link: string;
  password: string;
  vaultId: string;
  tag: string;
}

/** A browser owner with a new vault whose first block holds `text`. */
async function ownerWithVault(
  page: Page,
  browser: Browser,
  newApi: NewApi,
  text = "Shared notes",
): Promise<SharedVault> {
  await browserOwner(page, browser, newApi);
  const vaults = new VaultPage(page);
  const serverId = await vaults.create();
  if (text) {
    await vaults.editor(1).click();
    await page.keyboard.type(text);
    await vaults.saved();
  }
  const link = (await vaults.shareLink.textContent()) ?? "";
  const password = (await vaults.sharePassword.textContent()) ?? "";
  return {
    vaults,
    serverId,
    link,
    password,
    vaultId: await vaults.vaultId(),
    tag: await vaultTag(serverId),
  };
}

/** Opens the vault in `page` with its password and waits for the open view. */
async function openAsViewer(
  page: Page,
  shared: SharedVault,
  text = "Shared notes",
): Promise<ViewerPage> {
  const viewer = new ViewerPage(page);
  await viewer.goto(shared.link);
  await viewer.enter(shared.password);
  await expect(viewer.live).toBeVisible({ timeout: 15_000 });
  if (text) await expect(viewer.block(1)).toHaveText(text);
  return viewer;
}

/** Another well-formed vault ID: the last character changed. */
function otherId(id: string): string {
  return `${id.slice(0, -1)}${id.endsWith("Z") ? "Y" : "Z"}`;
}

/** The same letters and digits with the same number of hyphens, one of them in another gap. */
function movedHyphen(id: string): string {
  const symbols = id.replaceAll("-", "");
  const used = new Set<number>();
  let seen = 0;
  for (const c of id) {
    if (c === "-") used.add(seen);
    else seen += 1;
  }
  const free = [1, 2, 3, 4, 5, 6, 7].find((gap) => !used.has(gap))!;
  used.delete([...used][0]);
  used.add(free);
  return [...symbols].map((c, i) => (used.has(i) ? `-${c}` : c)).join("");
}

/** Presses Tab until `target` has focus — keyboard only — failing after `max` presses. */
async function tabTo(page: Page, target: Locator, max = 30): Promise<void> {
  for (let i = 0; i < max; i++) {
    if (await target.evaluate((el) => el === document.activeElement)) return;
    await page.keyboard.press("Tab");
  }
  throw new Error("target never received focus with Tab");
}

/** Calls the API from inside the page with its own cookies (writes carry the header). */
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

test.describe("Sharing — the link, the password and the viewer @ui", () => {
  test.beforeEach(async () => {
    await allure.epic("Scenarios");
    await allure.feature("Sharing");
  });

  test("01 A browser with no account opens the link, enters the password and sees the text; the owner sees one viewer", async ({
    page,
    browser,
    newApi,
    snap,
    expectAccessible,
  }, testInfo) => {
    const shared = await ownerWithVault(page, browser, newApi);
    const { context, page: viewerPage } = await newActor(browser, testInfo, "viewer");
    try {
      const viewer = new ViewerPage(viewerPage);
      await test.step("The link opens the gate with the vault ID and a password field", async () => {
        await viewer.goto(shared.link);
        await viewer.ready();
        await expect(viewer.gateHeading).toBeVisible();
        await expect(viewerPage.getByText(`Vault ${shared.link.split("#")[1]}`)).toBeVisible();
        await expect(viewerPage).toHaveTitle("Zara");
        await snapPage(viewerPage, testInfo, 1, "gate");
        await expectAccessible(viewerPage);
      });
      await test.step("The password opens it: name, text, live indicator, time left", async () => {
        await viewer.enter(shared.password.toLowerCase());
        await expect(viewer.name).toHaveText("Untitled vault", { timeout: 15_000 });
        await expect(viewer.block(1)).toHaveText("Shared notes");
        await expect(viewer.live).toHaveText(/Live · expires in (4h 5\dm|5h 0m)/);
        await snapPage(viewerPage, testInfo, 2, "open");
        await expectAccessible(viewerPage);
      });
      await test.step("The owner sees “Viewing now: 1” live", async () => {
        await expect(page.getByTestId("viewing-now")).toHaveText("1", { timeout: 10_000 });
        await snap("owner-sees-viewer");
      });
      await test.step("The viewer leaves; the count drops", async () => {
        await viewerPage.goto("about:blank");
        await expect(page.getByTestId("viewing-now")).toHaveText("0", { timeout: 10_000 });
      });
    } finally {
      await context.close();
    }
  });

  test("02 The viewer types the address: only the exact ID opens the vault; a wrong ID, or one whose hyphens are missing or moved, counts against no vault", async ({
    page,
    browser,
    newApi,
    snap,
    expectAccessible,
  }, testInfo) => {
    const shared = await ownerWithVault(page, browser, newApi);
    const { context, page: viewerPage } = await newActor(browser, testInfo, "viewer");
    try {
      const viewer = new ViewerPage(viewerPage);
      const id = shared.vaultId;
      const typeAddress = async (typed: string) => {
        await viewerPage.goto("/v");
        await expect(viewer.vaultIdField).toBeVisible();
        await viewer.vaultIdField.fill(typed);
        await viewer.passwordField.fill(shared.password);
        await viewer.open.click();
      };
      await test.step("/v without a fragment asks for the vault ID", async () => {
        await viewerPage.goto("/v");
        await expect(viewer.gateHeading).toBeVisible();
        await expect(viewer.vaultIdField).toBeVisible();
        await snapPage(viewerPage, testInfo, 1, "type-the-address");
        await expectAccessible(viewerPage);
      });
      await test.step("A wrong ID: the unavailable message, nothing counted", async () => {
        await typeAddress(otherId(id));
        await expect(viewer.error).toHaveText("That vault isn't available. Check the ID.", {
          timeout: 20_000,
        });
        await expect(viewer.vaultIdField).toBeVisible();
        const row = await shareRow(shared.serverId);
        expect(row.failed_total).toBe(0);
        await snapPage(viewerPage, testInfo, 2, "wrong-id");
      });
      for (const [label, typed] of [
        ["without its hyphens", id.replaceAll("-", "")],
        ["with a hyphen moved", movedHyphen(id)],
      ] as const) {
        await test.step(`Typed ${label}: not available, nothing counted`, async () => {
          expect(typed).not.toBe(id);
          await typeAddress(typed);
          await expect(viewer.error).toHaveText("That vault isn't available. Check the ID.", {
            timeout: 20_000,
          });
          expect((await shareRow(shared.serverId)).failed_total).toBe(0);
        });
      }
      await test.step("Typed exactly as shown: the vault opens", async () => {
        await typeAddress(id);
        await expect(viewer.block(1)).toHaveText("Shared notes", { timeout: 20_000 });
        expect(new URL(viewerPage.url()).hash).toBe(`#${id}`);
      });
      const attempts = await query<{ succeeded: boolean }>(
        "SELECT a.succeeded FROM viewer_attempts a WHERE a.vault_id = $1",
        [shared.serverId],
      );
      expect(attempts.every((a) => a.succeeded)).toBe(true);
      expect((await shareRow(shared.serverId)).failed_total).toBe(0);
      await test.step("A malformed link fragment shows the unavailable screen", async () => {
        await viewerPage.goto("/v#not-an-id!");
        await expect(viewer.unavailable).toBeVisible();
        await snap("owner");
        await snapPage(viewerPage, testInfo, 3, "unavailable");
        await expectAccessible(viewerPage);
      });
    } finally {
      await context.close();
    }
  });

  test("03 Live: what the owner types appears for the viewer within a second, without a reload", async ({
    page,
    browser,
    newApi,
  }, testInfo) => {
    const shared = await ownerWithVault(page, browser, newApi);
    const { context, page: viewerPage } = await newActor(browser, testInfo, "viewer");
    try {
      const viewer = await openAsViewer(viewerPage, shared);
      let navigations = 0;
      viewerPage.on("framenavigated", () => (navigations += 1));
      await test.step("The owner types more; the viewer sees it", async () => {
        await shared.vaults.editor(1).click();
        await page.keyboard.press("End");
        await page.keyboard.type(" and a live line");
        await shared.vaults.saved();
        await expect(viewer.block(1)).toHaveText("Shared notes and a live line", {
          timeout: 1_500,
        });
      });
      await test.step("A new block and a rename arrive as well", async () => {
        await shared.vaults.addText.click();
        await shared.vaults.editor(2).click();
        await page.keyboard.type("Second block");
        await shared.vaults.name.fill("Trip plan");
        await shared.vaults.saved();
        await expect(viewer.block(2)).toHaveText("Second block", { timeout: 3_000 });
        await expect(viewer.name).toHaveText("Trip plan", { timeout: 3_000 });
      });
      expect(navigations).toBe(0);
      await snapPage(viewerPage, testInfo, 1, "live");
    } finally {
      await context.close();
    }
  });

  test("04 The viewer page offers nothing that changes content", async ({
    page,
    browser,
    newApi,
  }, testInfo) => {
    const shared = await ownerWithVault(page, browser, newApi);
    const { context, page: viewerPage } = await newActor(browser, testInfo, "viewer");
    try {
      await openAsViewer(viewerPage, shared);
      await expect(viewerPage.getByRole("button")).toHaveCount(0);
      await expect(viewerPage.getByRole("textbox")).toHaveCount(0);
      await expect(viewerPage.locator('[contenteditable="true"]')).toHaveCount(0);
      await expect(viewerPage.getByRole("toolbar")).toHaveCount(0);
      // The viewer's cookies give no owner route: a write from its page is refused.
      const write = await inPage(viewerPage, "POST", `/api/v1/vaults/${shared.serverId}/items`, {
        id: crypto.randomUUID(),
        type: "text",
        encPayload: "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA",
      });
      expect(write.status).toBe(401);
      await snapPage(viewerPage, testInfo, 1, "read-only");
    } finally {
      await context.close();
    }
  });

  test("05 One wrong password: the message, and a 30-second wait the API enforces even past the page", async ({
    page,
    browser,
    newApi,
  }, testInfo) => {
    const shared = await ownerWithVault(page, browser, newApi);
    const { context, page: viewerPage } = await newActor(browser, testInfo, "viewer");
    try {
      const viewer = new ViewerPage(viewerPage);
      await viewer.goto(shared.link);
      const wrong = shared.password === "AAAAAA" ? "BBBBBB" : "AAAAAA";
      await viewer.enter(wrong);
      await expect(viewer.message).toHaveText(
        /^Wrong password\. Try again in (30|29|28)s\. 2 attempts left today\.$/,
      );
      await expect(viewer.passwordField).toBeDisabled();
      await expect(viewer.open).toBeDisabled();
      await snapPage(viewerPage, testInfo, 1, "wait");
      const bypass = await inPage(viewerPage, "POST", `/api/v1/share/${shared.tag}/unlock`, {
        pwEpoch: 1,
        verifier: "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA",
      });
      expect(bypass.status).toBe(429);
      expect(bypass.body.code).toBe("SHARE_WAIT");
      expect((bypass.body.data as { retryInSeconds: number }).retryInSeconds).toBeGreaterThan(20);
      expect((await shareRow(shared.serverId)).failed_total).toBe(1);
      await expect(page.getByTestId("failed-total")).toHaveText("1");
      await expect(page.getByTestId("failed-on-password")).toHaveText("1 / 20");
    } finally {
      await context.close();
    }
  });

  test("06 A new browser is a new viewer with three fresh attempts", async ({
    page,
    browser,
    newApi,
  }, testInfo) => {
    const shared = await ownerWithVault(page, browser, newApi);
    const wrong = shared.password === "AAAAAA" ? "BBBBBB" : "AAAAAA";
    const first = await newActor(browser, testInfo, "first");
    const second = await newActor(browser, testInfo, "second");
    try {
      const a = new ViewerPage(first.page);
      await a.goto(shared.link);
      await a.enter(wrong);
      await expect(a.message).toContainText("2 attempts left today.");
      const b = new ViewerPage(second.page);
      await b.goto(shared.link);
      await b.ready();
      await expect(b.message).toHaveText("");
      const greeting = await inPage(second.page, "POST", `/api/v1/share/${shared.tag}/hello`);
      expect((greeting.body.data as { attemptsLeft: number }).attemptsLeft).toBe(3);
      await b.enter(shared.password);
      await expect(b.block(1)).toHaveText("Shared notes", { timeout: 15_000 });
    } finally {
      await first.context.close();
      await second.context.close();
    }
  });

  test("07 Eleven failures across viewers warn the owner live; Dismiss hides the warning until eleven more", async ({
    page,
    browser,
    newApi,
    snap,
  }) => {
    const shared = await ownerWithVault(page, browser, newApi);
    const banner = page.getByTestId("attempts-banner");
    await test.step("Ten failures: no warning yet", async () => {
      await failFromNewViewers(newApi, shared.tag, 10);
      await expect(page.getByTestId("failed-total")).toHaveText("10", { timeout: 5_000 });
      await expect(banner).toHaveCount(0);
    });
    await test.step("The eleventh shows the warning live", async () => {
      await failFromNewViewers(newApi, shared.tag, 1);
      await expect(banner).toContainText("11 failed password attempts", { timeout: 5_000 });
      await expect(banner.getByRole("button", { name: "Change password" })).toBeVisible();
      await snap("warning");
    });
    await test.step("The vault list marks it", async () => {
      await shared.vaults.back.click();
      await expect(page.getByTestId("vault-warning")).toHaveText("11 failed attempts");
      await page.getByTestId("vault-row").click();
      await expect(banner).toBeVisible();
    });
    await test.step("Dismiss hides it, also after a reload", async () => {
      await banner.getByRole("button", { name: "Dismiss" }).click();
      await expect(banner).toHaveCount(0);
      await page.reload();
      await expect(shared.vaults.shareLink).toBeVisible({ timeout: 15_000 });
      await expect(banner).toHaveCount(0);
      expect((await shareRow(shared.serverId)).failed_ack).toBe(11);
    });
    await test.step("Rotate (the total stays), then eleven more failures bring the warning back", async () => {
      // A rotation keeps the second series under 20 on one password, so it is not rotated by itself.
      await page.getByRole("button", { name: "Rotate" }).click();
      await expect.poll(async () => (await shareRow(shared.serverId)).pw_epoch).toBe(2);
      await failFromNewViewers(newApi, shared.tag, 10, 2);
      await expect(page.getByTestId("failed-total")).toHaveText("21", { timeout: 5_000 });
      await expect(banner).toHaveCount(0);
      await failFromNewViewers(newApi, shared.tag, 1, 2);
      await expect(banner).toContainText("22 failed password attempts", { timeout: 5_000 });
      await snap("warning-again");
    });
  });

  test("08 Twenty failures on one password with the owner connected: it changes by itself, the old one fails, an open viewer returns to the gate", async ({
    page,
    browser,
    newApi,
    snap,
  }, testInfo) => {
    const shared = await ownerWithVault(page, browser, newApi);
    const reader = await newActor(browser, testInfo, "reader");
    const late = await newActor(browser, testInfo, "late");
    try {
      const open = await openAsViewer(reader.page, shared);
      await expect(page.getByTestId("viewing-now")).toHaveText("1", { timeout: 10_000 });
      await failFromNewViewers(newApi, shared.tag, 20);
      await test.step("The owner's browser rotates at once and shows the notice", async () => {
        await expect(page.getByTestId("auto-rotated-banner")).toContainText(
          "Password changed automatically",
          { timeout: 15_000 },
        );
        await expect(shared.vaults.sharePassword).not.toHaveText(shared.password);
        await expect(shared.vaults.sharePassword).toHaveText(/^[A-Z0-9]{6}$/);
        await expect(page.getByTestId("failed-on-password")).toHaveText("0 / 20");
        const row = await shareRow(shared.serverId);
        expect(row).toMatchObject({
          pw_epoch: 2,
          rotation_pending: false,
          failed_total: 20,
          failed_on_epoch: 0,
        });
        await snap("changed-automatically");
      });
      await test.step("The open viewer is back at the gate", async () => {
        await expect(open.gateHeading).toBeVisible({ timeout: 10_000 });
        await expect(open.block(1)).toHaveCount(0);
        await snapPage(reader.page, testInfo, 1, "back-to-gate");
      });
      await test.step("The old password no longer opens the vault; the new one does", async () => {
        const viewer = new ViewerPage(late.page);
        await viewer.goto(shared.link);
        await viewer.enter(shared.password);
        await expect(viewer.message).toContainText("Wrong password.");
        const fresh = (await shared.vaults.sharePassword.textContent()) ?? "";
        await open.enter(fresh);
        await expect(open.block(1)).toHaveText("Shared notes", { timeout: 15_000 });
      });
      await test.step("OK dismisses the notice for good", async () => {
        await page.getByTestId("auto-rotated-banner").getByRole("button", { name: "OK" }).click();
        await expect(page.getByTestId("auto-rotated-banner")).toHaveCount(0);
        await page.reload();
        await expect(shared.vaults.shareLink).toBeVisible({ timeout: 15_000 });
        await expect(page.getByTestId("auto-rotated-banner")).toHaveCount(0);
      });
    } finally {
      await reader.context.close();
      await late.context.close();
    }
  });

  test("09 Twenty failures with the owner away: attempts are refused until the owner returns, then it changes at once", async ({
    page,
    browser,
    newApi,
    snap,
  }) => {
    const shared = await ownerWithVault(page, browser, newApi);
    await page.goto("about:blank");
    await failFromNewViewers(newApi, shared.tag, 20);
    await test.step("Pending: further attempts are refused and not counted", async () => {
      const viewer = await ApiViewer.create(newApi, shared.tag);
      const greeting = await viewer.greet();
      expect(greeting.paused).toBe(true);
      const refused = await viewer.fail();
      expect(refused.status()).toBe(409);
      expect((await refused.json()).code).toBe("SHARE_PAUSED");
      expect(await shareRow(shared.serverId)).toMatchObject({
        failed_total: 20,
        rotation_pending: true,
        pw_epoch: 1,
      });
    });
    await test.step("The owner opens the app: the password changes at once", async () => {
      await page.goto("/");
      await expect
        .poll(async () => (await shareRow(shared.serverId)).pw_epoch, { timeout: 15_000 })
        .toBe(2);
      expect((await shareRow(shared.serverId)).rotation_pending).toBe(false);
      await page.getByTestId("vault-row").click();
      await expect(page.getByTestId("auto-rotated-banner")).toBeVisible({ timeout: 15_000 });
      await expect(shared.vaults.sharePassword).not.toHaveText(shared.password);
      await snap("changed-on-return");
    });
  });

  test("10 Manual rotation: one click shows a new password, the old one is refused, viewer sessions end", async ({
    page,
    browser,
    newApi,
    snap,
  }, testInfo) => {
    const shared = await ownerWithVault(page, browser, newApi);
    const reader = await newActor(browser, testInfo, "reader");
    const late = await newActor(browser, testInfo, "late");
    try {
      const open = await openAsViewer(reader.page, shared);
      expect((await shareRow(shared.serverId)).sessions).toBe(1);
      await page.getByRole("button", { name: "Rotate" }).click();
      await expect(shared.vaults.sharePassword).not.toHaveText(shared.password, {
        timeout: 15_000,
      });
      const fresh = (await shared.vaults.sharePassword.textContent()) ?? "";
      expect(fresh).toMatch(/^[A-Z0-9]{6}$/);
      await expect(page.getByTestId("auto-rotated-banner")).toHaveCount(0);
      await snap("rotated");
      expect(await shareRow(shared.serverId)).toMatchObject({ pw_epoch: 2, sessions: 0 });
      await expect(open.gateHeading).toBeVisible({ timeout: 10_000 });
      await expect(open.message).toHaveText(
        "The password was changed. Ask the sender for the new one.",
      );
      await snapPage(reader.page, testInfo, 1, "back-to-gate");
      const viewer = new ViewerPage(late.page);
      await viewer.goto(shared.link);
      await viewer.enter(shared.password);
      await expect(viewer.message).toContainText("Wrong password.");
      await open.enter(fresh);
      await expect(open.block(1)).toHaveText("Shared notes", { timeout: 15_000 });
      // The content was not re-encrypted: the same item revision opens with the same vault key.
      const items = await query<{ rev: string }>(
        "SELECT rev FROM vault_items WHERE vault_id = $1",
        [shared.serverId],
      );
      expect(items.map((i) => Number(i.rev))).toEqual([2]);
    } finally {
      await reader.context.close();
      await late.context.close();
    }
  });

  test("11 The viewer reloads and restarts the browser: the vault reopens without the password, until a rotation", async ({
    page,
    browser,
    newApi,
  }, testInfo) => {
    const shared = await ownerWithVault(page, browser, newApi);
    const profile = await mkdtemp(path.join(os.tmpdir(), "zara-viewer-"));
    const options = {
      baseURL: BASE_URL,
      locale: "en-GB",
      recordVideo: { dir: path.join(RUN_DIR, "videos", slug(testInfo.title)) },
    };
    let context = await chromium.launchPersistentContext(profile, options);
    try {
      let viewerPage = context.pages()[0] ?? (await context.newPage());
      await openAsViewer(viewerPage, shared);
      await test.step("A reload reopens the vault without the password", async () => {
        await viewerPage.reload();
        await expect(new ViewerPage(viewerPage).block(1)).toHaveText("Shared notes", {
          timeout: 15_000,
        });
        await expect(new ViewerPage(viewerPage).passwordField).toHaveCount(0);
      });
      await test.step("A browser restart reopens it as well", async () => {
        await context.close();
        context = await chromium.launchPersistentContext(profile, options);
        viewerPage = context.pages()[0] ?? (await context.newPage());
        await new ViewerPage(viewerPage).goto(shared.link);
        await expect(new ViewerPage(viewerPage).block(1)).toHaveText("Shared notes", {
          timeout: 15_000,
        });
        await snapPage(viewerPage, testInfo, 1, "after-restart");
      });
      await test.step("After a rotation, it asks for the password again", async () => {
        await page.getByRole("button", { name: "Rotate" }).click();
        await expect.poll(async () => (await shareRow(shared.serverId)).pw_epoch).toBe(2);
        await context.close();
        context = await chromium.launchPersistentContext(profile, options);
        viewerPage = context.pages()[0] ?? (await context.newPage());
        const viewer = new ViewerPage(viewerPage);
        await viewer.goto(shared.link);
        await viewer.ready();
        await expect(viewer.gateHeading).toBeVisible();
        await expect(viewer.block(1)).toHaveCount(0);
        const kept = await viewerPage.evaluate(
          () =>
            new Promise<number>((resolve) => {
              const open = indexedDB.open("zara-keys");
              open.onsuccess = () => {
                const count = open.result.transaction("keys").objectStore("keys").count();
                count.onsuccess = () => resolve(count.result);
              };
            }),
        );
        expect(kept, "the refused key was forgotten").toBe(0);
        await snapPage(viewerPage, testInfo, 2, "gate-after-rotation");
      });
    } finally {
      await context.close();
      await rm(profile, { recursive: true, force: true });
    }
  });

  test("12 Adversarial: no request and no stored value holds the vault ID or the password; the right password with a wrong ID opens nothing", async ({
    page,
    browser,
    newApi,
  }, testInfo) => {
    const shared = await ownerWithVault(page, browser, newApi);
    const { context, page: viewerPage } = await newActor(browser, testInfo, "viewer");
    const seen: { url: string; rest: string }[] = [];
    viewerPage.on("request", (request) => {
      if (!request.url().startsWith("http")) return;
      seen.push({
        url: request.url(),
        rest: `${request.postData() ?? ""} ${JSON.stringify(request.headers())}`,
      });
    });
    try {
      await test.step("The right password with a wrong ID: unavailable", async () => {
        await viewerPage.goto("/v");
        await new ViewerPage(viewerPage).vaultIdField.fill(otherId(shared.vaultId));
        await new ViewerPage(viewerPage).passwordField.fill(shared.password);
        await new ViewerPage(viewerPage).open.click();
        await expect(new ViewerPage(viewerPage).error).toHaveText(
          "That vault isn't available. Check the ID.",
          { timeout: 20_000 },
        );
      });
      await openAsViewer(viewerPage, shared);
      const bare = shared.vaultId.replaceAll("-", "");
      // What leaves the browser: the path and query of each URL (a fragment is never sent), the
      // body and the headers (Referrer-Policy: no-referrer).
      const leaks = seen.filter(({ url, rest }) => {
        const sent = `${new URL(url).pathname}${new URL(url).search} ${rest}`;
        return [shared.vaultId, bare, shared.password].some((secret) => sent.includes(secret));
      });
      expect(leaks).toEqual([]);
      expect(seen.length).toBeGreaterThan(3);
      const hits = await columnsContaining({
        text: [shared.vaultId, bare, shared.password],
        bytes: [Buffer.from(shared.vaultId), Buffer.from(shared.password)],
      });
      expect(hits).toEqual([]);
    } finally {
      await context.close();
    }
  });

  test("13 The gate works with the keyboard alone", async ({ page, browser, newApi }, testInfo) => {
    const shared = await ownerWithVault(page, browser, newApi);
    const { context, page: viewerPage } = await newActor(browser, testInfo, "viewer");
    try {
      const viewer = new ViewerPage(viewerPage);
      await viewerPage.goto("/v");
      await tabTo(viewerPage, viewer.vaultIdField);
      await viewerPage.keyboard.type(shared.vaultId);
      await viewerPage.keyboard.press("Tab");
      await expect(viewer.passwordField).toBeFocused();
      await viewerPage.keyboard.type(shared.password.toLowerCase());
      await expect(viewer.passwordField).toHaveValue(shared.password);
      await viewerPage.keyboard.press("Enter");
      await expect(viewer.block(1)).toHaveText("Shared notes", { timeout: 20_000 });
      await snapPage(viewerPage, testInfo, 1, "opened-by-keyboard");
    } finally {
      await context.close();
    }
  });
});
