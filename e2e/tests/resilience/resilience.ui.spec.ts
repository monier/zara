import path from "node:path";
import type { APIRequestContext, Browser, Page, Response, TestInfo } from "@playwright/test";
import * as allure from "allure-js-commons";
import { ADMIN, newClientAddress } from "../../helpers/accounts";
import { RUN_DIR, slug } from "../../helpers/artifacts";
import { FAKE_PICKER, fileContent, privateFileHash, sha256 } from "../../helpers/files";
import { PROXY_BROWSER_URL, watchContext } from "../../helpers/securityWatch";
import { ApiViewer, shareRow, vaultTag } from "../../helpers/sharing";
import { browserOwner } from "../../helpers/vaults";
import { expect, snapPage, test } from "../../fixtures/test";
import { AuthPage } from "../../pages/AuthPage";
import { ShellPage } from "../../pages/ShellPage";
import { VaultPage } from "../../pages/VaultPage";
import { ViewerPage } from "../../pages/ViewerPage";

// Resilience, part one: scenarios that need no restart. Two instances behind a round-robin proxy
// serve one vault's owner and viewer; and the neutral metadata holds on every screen of the app.

type NewApi = (o?: { clientAddress?: string; baseURL?: string }) => Promise<APIRequestContext>;

const PEER_URL = process.env.E2E_PEER_URL ?? "http://api-peer:8080";

/** A recorded, watched browser context reaching the app at `baseURL`. */
async function actorAt(browser: Browser, testInfo: TestInfo, name: string, baseURL: string) {
  const context = await browser.newContext({
    baseURL,
    locale: "en-GB",
    extraHTTPHeaders: { "X-Forwarded-For": newClientAddress() },
    recordVideo: { dir: path.join(RUN_DIR, "videos", `${slug(testInfo.title)}-${name}`) },
  });
  await watchContext(context);
  return { context, page: await context.newPage() };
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

/** Response headers that would describe the product (names allowed: they are technical). */
const DESCRIPTIVE = /vault|share|encrypt|secret|password|privacy|zero.?knowledge|confidential/i;

test.describe("Resilience — several instances and the whole app @ui", () => {
  test.beforeEach(async () => {
    await allure.epic("Scenarios");
    await allure.feature("Resilience");
  });

  test("02 Two instances behind a round-robin proxy: the viewer's edits, files, rotation and expiry all arrive, and a wrong-password wait started on one instance holds on the other", async ({
    page,
    browser,
    newApi,
    snap,
  }, testInfo) => {
    test.setTimeout(240_000);
    await browserOwner(page, browser, newApi);
    const vaults = new VaultPage(page);
    const serverId = await vaults.create();
    await vaults.editor(1).click();
    await page.keyboard.type("Served by any instance");
    await vaults.saved();
    const link = (await vaults.shareLink.textContent()) ?? "";
    let password = (await vaults.sharePassword.textContent()) ?? "";
    const tag = await vaultTag(serverId);
    // The viewer reaches the app only through the proxy: its requests and its live stream land on
    // either instance, turn by turn. The owner stays on the main instance.
    const reader = await actorAt(browser, testInfo, "viewer", PROXY_BROWSER_URL);
    await reader.context.addInitScript(FAKE_PICKER);
    const viewer = new ViewerPage(reader.page);
    const fileName = "both-instances.txt";
    const file = { name: fileName, mimeType: "text/plain", buffer: fileContent(9000, fileName) };
    try {
      await test.step("The viewer opens the vault through the proxy", async () => {
        await viewer.goto(link);
        await viewer.enter(password);
        await expect(viewer.block(1)).toHaveText("Served by any instance", { timeout: 20_000 });
        await snapPage(reader.page, testInfo, 1, "viewer-open");
      });

      await test.step("An edit made on one instance appears for the viewer at once", async () => {
        await vaults.editor(1).click();
        await page.keyboard.press("End");
        await page.keyboard.type(", live");
        await vaults.saved();
        await expect(viewer.block(1)).toHaveText("Served by any instance, live", {
          timeout: 10_000,
        });
      });

      await test.step("A file uploaded on one instance is downloaded through both, byte for byte", async () => {
        await vaults.fileInput.setInputFiles([file]);
        await expect(vaults.fileRow(fileName)).toHaveAttribute("data-state", "ready", {
          timeout: 60_000,
        });
        await expect(viewer.download(fileName)).toBeVisible({ timeout: 20_000 });
        await viewer.download(fileName).click();
        await expect(viewer.filesMessage).toHaveText(`${fileName} downloaded.`, {
          timeout: 60_000,
        });
        expect(await privateFileHash(reader.page, `picked-${fileName}`)).toBe(sha256(file.buffer));
        await snapPage(reader.page, testInfo, 2, "viewer-file");
      });

      await test.step("A wrong-password wait started on one instance is enforced by the other", async () => {
        // Directly: the failure on the main instance, the next attempt on the second one.
        const direct = await ApiViewer.create(newApi, tag);
        await direct.greet();
        expect((await direct.fail()).status()).toBe(401);
        const peer = new ApiViewer(await newApi({ baseURL: PEER_URL }), tag);
        peer.viewerCookie = direct.viewerCookie;
        const refused = await peer.fail();
        expect(refused.status()).toBe(429);
        expect((await refused.json()).code).toBe("SHARE_WAIT");
        // Through the proxy: whichever instance takes each of the next attempts refuses them all.
        const proxied = new ApiViewer(await newApi({ baseURL: PROXY_BROWSER_URL }), tag);
        await proxied.greet();
        expect((await proxied.fail()).status()).toBe(401);
        for (let i = 0; i < 4; i++) {
          const again = await proxied.fail();
          expect(again.status()).toBe(429);
          expect((await again.json()).code).toBe("SHARE_WAIT");
        }
        expect((await shareRow(serverId)).failed_total, "refused attempts are not counted").toBe(2);
      });

      await test.step("A rotation sends the viewer back to the gate; the new password opens it again", async () => {
        await page.getByRole("button", { name: "Rotate" }).click();
        await expect(vaults.sharePassword).not.toHaveText(password, { timeout: 15_000 });
        password = (await vaults.sharePassword.textContent()) ?? "";
        await expect(viewer.gateHeading).toBeVisible({ timeout: 15_000 });
        await viewer.enter(password);
        await expect(viewer.block(1)).toHaveText("Served by any instance, live", {
          timeout: 20_000,
        });
      });

      await test.step("The vault's expiry, moved a few seconds ahead, reaches the viewer through the proxy", async () => {
        const detail = await inPage(page, "GET", `/api/v1/vaults/${serverId}`);
        const vault = (detail.body.data as { vault: { encName: string } }).vault;
        const changed = await inPage(page, "PUT", `/api/v1/vaults/${serverId}`, {
          encName: vault.encName,
          expiresAt: new Date(Date.now() + 5_000).toISOString(),
        });
        expect(changed.status).toBe(200);
        await expect(viewer.unavailable).toBeVisible({ timeout: 45_000 });
        await expect(vaults.unavailable).toBeVisible({ timeout: 30_000 });
        await snapPage(reader.page, testInfo, 3, "viewer-expired");
        await snap("owner-expired");
      });
    } finally {
      await reader.context.close();
    }
  });

  test("04 On every screen the document title is exactly Zara, no descriptive metadata exists, and no response header describes the product", async ({
    page,
    snap,
  }) => {
    test.setTimeout(180_000);
    const shell = new ShellPage(page);
    const headers: { url: string; name: string; value: string }[] = [];
    page.on("response", (response: Response) => {
      void response
        .headersArray()
        .then((list) => {
          for (const header of list) {
            headers.push({
              url: response.url(),
              name: header.name.toLowerCase(),
              value: header.value,
            });
          }
        })
        .catch(() => undefined);
    });

    const checkScreen = async (label: string) => {
      await page.waitForLoadState("networkidle");
      await expect(page, label).toHaveTitle("Zara");
      const head = await shell.headElements();
      const metas = head.filter((element) => element.tag === "meta");
      expect(
        metas.map((m) => Object.keys(m.attributes).sort()),
        label,
      ).toEqual([["charset"], ["content", "name"]]);
      expect(metas[1].attributes.name).toBe("viewport");
      expect(
        head.filter((e) => e.tag === "title").map((e) => e.text),
        label,
      ).toEqual(["Zara"]);
      for (const element of head)
        expect(["meta", "title", "link", "script"]).toContain(element.tag);
      for (const linkTag of head.filter((element) => element.tag === "link")) {
        expect(["icon", "stylesheet", "modulepreload"]).toContain(linkTag.attributes.rel);
      }
      await expect(
        page.locator(
          'link[rel="manifest"], meta[property^="og:"], meta[name^="twitter:"], meta[name="description"], meta[name="keywords"], meta[name="application-name"], script[type="application/ld+json"]',
        ),
        label,
      ).toHaveCount(0);
      expect(await page.evaluate(() => document.title), label).toBe("Zara");
    };

    await test.step("Signed out: sign-in, registration, the viewer's gate and the unavailable screen", async () => {
      for (const route of ["/signin", "/register", "/v", "/v#Ab3x-9KqT", "/no-such-page"]) {
        await page.goto(route);
        await checkScreen(route);
      }
      await snap("signed-out");
    });

    await test.step("Signed in as the SuperAdmin: vaults, a vault, users, settings, jobs and a job run", async () => {
      const auth = new AuthPage(page);
      await page.goto("/signin");
      await auth.signIn(ADMIN.email, ADMIN.password);
      await expect(page.getByRole("heading", { level: 1, name: "Vaults" })).toBeVisible({
        timeout: 30_000,
      });
      await checkScreen("/");
      const vaults = new VaultPage(page);
      const serverId = await vaults.create();
      await checkScreen("vault page");
      const viewerLink = (await vaults.shareLink.textContent()) ?? "";
      for (const route of ["/users", "/settings", "/jobs"]) {
        await page.goto(route);
        await checkScreen(route);
      }
      const runs = await inPage(page, "GET", "/api/v1/admin/job-runs?take=1");
      const firstRun = ((runs.body.data as { items?: { id: number }[] }).items ?? [])[0];
      if (firstRun) {
        await page.goto(`/jobs/runs/${firstRun.id}`);
        await checkScreen("job run");
      }
      await page.goto(new URL(viewerLink).pathname + new URL(viewerLink).hash);
      await checkScreen("viewer gate of a real vault");
      await snap("signed-in");
      await page.goto(`/vaults/${serverId}`);
      await vaults.deleteVault.click();
      await vaults.confirmDelete.click();
      await expect(page.getByRole("heading", { level: 1, name: "Vaults" })).toBeVisible();
    });

    await test.step("No response header names or describes what the product is for", async () => {
      expect(headers.length).toBeGreaterThan(20);
      const names = new Set(headers.map((h) => h.name));
      for (const forbidden of ["server", "x-powered-by", "via", "x-generator", "link"]) {
        expect(names.has(forbidden), forbidden).toBe(false);
      }
      const descriptive = headers.filter(
        (h) =>
          !["set-cookie", "location"].includes(h.name) && DESCRIPTIVE.test(`${h.name}: ${h.value}`),
      );
      expect(descriptive.map((h) => `${h.name}: ${h.value}`)).toEqual([]);
    });
  });
});
