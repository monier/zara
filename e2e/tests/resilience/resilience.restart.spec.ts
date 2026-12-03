import { readFile } from "node:fs/promises";
import path from "node:path";
import type { APIRequestContext, Browser, Page, Request } from "@playwright/test";
import * as allure from "allure-js-commons";
import { ADMIN, PASSWORD, newClientAddress } from "../../helpers/accounts";
import { adminApi, newActor } from "../../helpers/admin";
import { RUN_DIR } from "../../helpers/artifacts";
import {
  MAIN_INSTANCES,
  answers,
  apiLogs,
  liveness,
  readiness,
  restartInstances,
  startInstances,
  startStorage,
  stopInstances,
  stopStorage,
} from "../../helpers/control";
import { query } from "../../helpers/db";
import { FAKE_PICKER, fileContent, privateFileHash, sha256 } from "../../helpers/files";
import { vaultRowExists } from "../../helpers/jobs";
import { ApiViewer, failFromNewViewers, shareRow, vaultTag } from "../../helpers/sharing";
import {
  SIMULATOR_CLIENT_SECRET,
  addSimulatorProvider,
  beginNodeSignOn,
  completeNodeSignOn,
  disableProvider,
  providerName,
  simulatedIdentity,
} from "../../helpers/sso";
import { apiOwner, browserOwner } from "../../helpers/vaults";
import { expect, snapPage, test } from "../../fixtures/test";
import { VaultPage } from "../../pages/VaultPage";
import { ViewerPage } from "../../pages/ViewerPage";

// Resilience, part two: scenarios that really restart the API containers (through the host-side
// control loop of `make e2e-run`, helpers/control.ts) or read the API's own logs. They run in the
// `resilience` project — after every other project, alone, one at a time — so a restart never cuts
// another scenario. The last one sums up the security watch of the whole run.

type NewApi = (o?: { clientAddress?: string; baseURL?: string }) => Promise<APIRequestContext>;

interface Shared {
  vaults: VaultPage;
  serverId: string;
  link: string;
  password: string;
  vaultId: string;
  tag: string;
}

async function ownerWithVault(page: Page, browser: Browser, newApi: NewApi, text: string) {
  await browserOwner(page, browser, newApi);
  const vaults = new VaultPage(page);
  const serverId = await vaults.create();
  await vaults.editor(1).click();
  await page.keyboard.type(text);
  await vaults.saved();
  const shared: Shared = {
    vaults,
    serverId,
    link: (await vaults.shareLink.textContent()) ?? "",
    password: (await vaults.sharePassword.textContent()) ?? "",
    vaultId: await vaults.vaultId(),
    tag: await vaultTag(serverId),
  };
  return shared;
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

/** Three counted failures of one viewer (the 30-second waits moved back in the database). */
async function lockViewer(viewer: ApiViewer, serverId: string) {
  await viewer.greet();
  for (let i = 0; i < 3; i++) {
    if (i > 0) {
      await query(
        "UPDATE viewer_attempts SET attempted_at = attempted_at - interval '31 seconds' WHERE vault_id = $1 AND NOT succeeded",
        [serverId],
      );
    }
    expect((await viewer.fail()).status()).toBe(401);
  }
}

interface Hello {
  attemptsLeft: number;
  paused: boolean;
  retryInSeconds?: number | null;
  lockedForSeconds?: number | null;
}

test.describe("Resilience — restarts and what the server keeps @ui", () => {
  test.beforeEach(async () => {
    await allure.epic("Scenarios");
    await allure.feature("Resilience");
  });

  test("01 Every instance restarts while an owner edits and a viewer watches: both stay signed in and unlocked, the live view resumes, counters and waits are unchanged, and a vault that expired meanwhile is deleted", async ({
    page,
    browser,
    newApi,
    snap,
  }, testInfo) => {
    test.setTimeout(300_000);
    const shared = await ownerWithVault(page, browser, newApi, "Written before the restart");
    const watcher = await newActor(browser, testInfo, "viewer");
    const waiting = await ApiViewer.create(newApi, shared.tag);
    const locked = await ApiViewer.create(newApi, shared.tag);
    const doomedOwner = await apiOwner(browser, newApi);
    let doomed = "";
    let expiresAt = 0;
    let before: { waiting: Hello; locked: Hello; at: number } | null = null;
    try {
      const viewer = new ViewerPage(watcher.page);
      await test.step("The viewer has the vault open; two other viewers have failed (one waiting, one locked)", async () => {
        await viewer.goto(shared.link);
        await viewer.enter(shared.password);
        await expect(viewer.block(1)).toHaveText("Written before the restart", { timeout: 20_000 });
        // Locked first: its waits are moved back in the database, which must not touch the other's.
        await lockViewer(locked, shared.serverId);
        await waiting.greet();
        expect((await waiting.fail()).status()).toBe(401);
        await expect(shared.vaults.failedTotal).toHaveText("4", { timeout: 15_000 });
        before = {
          waiting: (await waiting.greet()) as unknown as Hello,
          locked: (await locked.greet()) as unknown as Hello,
          at: Date.now(),
        };
        expect(before.waiting.retryInSeconds).toBeGreaterThan(20);
        expect(before.waiting).toMatchObject({ attemptsLeft: 2, paused: false });
        expect(before.locked.attemptsLeft).toBe(0);
        expect(before.locked.lockedForSeconds).toBeGreaterThan(86_000);
        await snap("before-restart-owner");
        await snapPage(watcher.page, testInfo, 1, "before-restart-viewer");
      });

      await test.step("Another vault's expiry is a few seconds ahead: it falls due while every instance is down", async () => {
        const vault = await doomedOwner.createVault();
        doomed = vault.id;
        expiresAt = Date.now() + 8_000;
        const response = await doomedOwner.call("PUT", `/api/v1/vaults/${vault.id}`, {
          encName: vault.encName,
          expiresAt: new Date(expiresAt).toISOString(),
        });
        expect(response.status(), await response.text()).toBe(200);
      });

      await test.step("Both instances of the schema stop, the expiry passes, then they start again", async () => {
        await stopInstances();
        expect(await answers("api")).toBe(false);
        expect(await answers("api-peer")).toBe(false);
        expect(await vaultRowExists(doomed), "nothing ran while every instance was down").toBe(
          true,
        );
        while (Date.now() < expiresAt + 2_000) await page.waitForTimeout(500);
        expect(await vaultRowExists(doomed)).toBe(true);
        await startInstances();
      });

      await test.step("The viewer's live view resumes by itself and receives the next edit", async () => {
        await shared.vaults.editor(1).click();
        await page.keyboard.press("End");
        await page.keyboard.type(" and after it");
        await shared.vaults.saved();
        await expect(viewer.block(1)).toHaveText("Written before the restart and after it", {
          timeout: 30_000,
        });
        await expect(viewer.live).toBeVisible();
        await snapPage(watcher.page, testInfo, 2, "after-restart-viewer");
      });

      await test.step("The owner is still signed in and unlocked: a reload opens the vault with the same link and password", async () => {
        await page.reload();
        await expect(shared.vaults.shareLink).toHaveText(shared.link, { timeout: 30_000 });
        await expect(shared.vaults.sharePassword).toHaveText(shared.password);
        await expect(shared.vaults.editor(1)).toHaveText("Written before the restart and after it");
        await expect(shared.vaults.failedTotal).toHaveText("4");
        await snap("after-restart-owner");
      });

      await test.step("Attempt counters and wait times are what they were", async () => {
        if (!before) throw new Error("no state before the restart");
        const elapsed = Math.round((Date.now() - before.at) / 1000);
        const lockedAfter = (await locked.greet()) as unknown as Hello;
        expect(lockedAfter.attemptsLeft).toBe(0);
        expect(lockedAfter.lockedForSeconds ?? 0).toBeGreaterThan(0);
        expect(
          Math.abs(
            (before.locked.lockedForSeconds ?? 0) - elapsed - (lockedAfter.lockedForSeconds ?? 0),
          ),
          "the 24-hour lock ends at the same moment",
        ).toBeLessThanOrEqual(3);
        const waitingAfter = (await waiting.greet()) as unknown as Hello;
        expect(waitingAfter.attemptsLeft).toBe(2);
        const expectedWait = Math.max(0, (before.waiting.retryInSeconds ?? 0) - elapsed);
        expect(Math.abs((waitingAfter.retryInSeconds ?? 0) - expectedWait)).toBeLessThanOrEqual(3);
        expect(await shareRow(shared.serverId)).toMatchObject({
          failed_total: 4,
          failed_on_epoch: 4,
          pw_epoch: 1,
          sessions: 1,
        });
      });

      await test.step("The vault that expired while everything was down is deleted once the instances are back", async () => {
        await expect.poll(() => vaultRowExists(doomed), { timeout: 60_000 }).toBe(false);
        expect((await doomedOwner.call("GET", `/api/v1/vaults/${doomed}`)).status()).toBe(404);
      });
    } finally {
      await watcher.context.close();
    }
  });

  test("03 Twenty failures with no owner connected, then a restart of every instance: attempts stay refused, and the owner's return changes the password at once", async ({
    page,
    browser,
    newApi,
    snap,
  }) => {
    test.setTimeout(240_000);
    const shared = await ownerWithVault(page, browser, newApi, "Rotation while away");
    await page.goto("about:blank");
    await failFromNewViewers(newApi, shared.tag, 20);
    expect(await shareRow(shared.serverId)).toMatchObject({ rotation_pending: true, pw_epoch: 1 });

    await test.step("Every instance restarts", async () => {
      await restartInstances();
    });

    await test.step("The pause survived: a new attempt is refused and not counted", async () => {
      const viewer = await ApiViewer.create(newApi, shared.tag);
      expect((await viewer.greet()).paused).toBe(true);
      const refused = await viewer.fail();
      expect(refused.status()).toBe(409);
      expect((await refused.json()).code).toBe("SHARE_PAUSED");
      expect(await shareRow(shared.serverId)).toMatchObject({
        failed_total: 20,
        rotation_pending: true,
        pw_epoch: 1,
      });
    });

    await test.step("The owner opens the app: the password changes at once, and the new one opens the vault", async () => {
      await page.goto("/");
      await expect
        .poll(async () => (await shareRow(shared.serverId)).pw_epoch, { timeout: 30_000 })
        .toBe(2);
      await page.getByTestId("vault-row").click();
      await expect(page.getByTestId("auto-rotated-banner")).toBeVisible({ timeout: 20_000 });
      await expect(shared.vaults.sharePassword).not.toHaveText(shared.password);
      await snap("changed-after-restart");
      const fresh = (await shared.vaults.sharePassword.textContent()) ?? "";
      const viewer = new ViewerPage(await page.context().newPage());
      await viewer.goto(shared.link);
      await viewer.enter(fresh);
      await expect(viewer.block(1)).toHaveText("Rotation while away", { timeout: 20_000 });
    });
  });

  test("05 The API's logs over a whole registration, sharing, unlocking, download and single sign-on hold no vault ID, tag, password, passphrase, verifier, auth key, client secret or storage secret key", async ({
    page,
    browser,
    newApi,
    snap,
  }, testInfo) => {
    test.setTimeout(240_000);
    const sent: { url: string; body: Record<string, unknown> }[] = [];
    const capture = (request: Request) => {
      if (request.method() !== "GET" && request.url().includes("/api/v1/")) {
        try {
          sent.push({
            url: request.url(),
            body: (request.postDataJSON() ?? {}) as Record<string, unknown>,
          });
        } catch {
          // a binary chunk: not JSON
        }
      }
    };
    page.on("request", capture);
    const fileName = "log-capture-notes.txt";
    const file = { name: fileName, mimeType: "text/plain", buffer: fileContent(5000, fileName) };
    const shared = await ownerWithVault(page, browser, newApi, "Nothing of this reaches a log");
    const viewerActor = await newActor(browser, testInfo, "viewer");
    viewerActor.page.on("request", capture);
    let secretValue = "";
    try {
      await test.step("The owner adds a file; a viewer unlocks the vault and downloads it", async () => {
        await shared.vaults.fileInput.setInputFiles([file]);
        await expect(shared.vaults.fileRow(fileName)).toHaveAttribute("data-state", "ready", {
          timeout: 60_000,
        });
        await viewerActor.context.addInitScript(FAKE_PICKER);
        const viewer = new ViewerPage(viewerActor.page);
        await viewer.goto(shared.link);
        await viewer.enter(shared.password);
        await expect(viewer.block(1)).toHaveText("Nothing of this reaches a log", {
          timeout: 20_000,
        });
        await viewer.download(fileName).click();
        await expect(viewer.filesMessage).toHaveText(`${fileName} downloaded.`, {
          timeout: 60_000,
        });
        expect(await privateFileHash(viewerActor.page, `picked-${fileName}`)).toBe(
          sha256(file.buffer),
        );
        await snapPage(viewerActor.page, testInfo, 1, "viewer-downloaded");
      });

      await test.step("A single sign-on completes with the provider's client secret", async () => {
        const admin = await adminApi(browser, await newApi());
        const provider = await addSimulatorProvider(admin, providerName("logs"));
        secretValue = SIMULATOR_CLIENT_SECRET;
        const start = await newApi({ clientAddress: newClientAddress() });
        const flow = await beginNodeSignOn(start, provider.id, simulatedIdentity("logs"));
        const done = await completeNodeSignOn(start, flow);
        expect(done.session).toBeTruthy();
        await disableProvider(admin, provider);
      });

      const logs =
        await test.step("The API's own logs are captured from both instances", async () => {
          const text = await apiLogs();
          // The capture is real: it holds this flow's requests, by route template.
          for (const route of [
            "/api/v1/auth/register",
            "/api/v1/vaults",
            "/api/v1/share/{tag}/unlock",
            "/api/v1/share/{tag}/items/{itemId}/chunks/{n}",
            "/api/v1/auth/oidc/callback",
          ]) {
            expect(text, `the logs record ${route}`).toContain(`"route":"${route}"`);
          }
          return text;
        });

      await test.step("None of the secrets appears in them, in any encoding", async () => {
        const register = sent.find((s) => s.url.endsWith("/api/v1/auth/register"));
        const unlock = sent.find(
          (s) => s.url.endsWith("/unlock") && typeof s.body.verifier === "string",
        );
        expect(register, "the registration was captured").toBeDefined();
        expect(unlock, "the unlock was captured").toBeDefined();
        const bytes = {
          authKey: String(register?.body.authKey),
          wrappedAccountKey: String(register?.body.wrappedAccountKey),
          verifier: String(unlock?.body.verifier),
          tag: shared.tag,
        };
        const forms = (b64url: string) => {
          const raw = Buffer.from(b64url, "base64url");
          return [
            b64url,
            raw.toString("base64"),
            raw.toString("base64").replace(/=+$/, ""),
            raw.toString("hex"),
          ];
        };
        const secrets: Record<string, string[]> = {
          "vault ID": [shared.vaultId, shared.vaultId.replaceAll("-", "")],
          "share password": [shared.password],
          "account password (the encryption passphrase)": [ADMIN.password, PASSWORD],
          "client secret": [secretValue],
          "storage secret key": [process.env.E2E_S3_SECRET_ACCESS_KEY ?? ""],
          ...Object.fromEntries(Object.entries(bytes).map(([name, value]) => [name, forms(value)])),
        };
        const found = Object.entries(secrets).flatMap(([name, values]) =>
          values.filter((v) => v && logs.includes(v)).map((v) => `${name}: ${v.slice(0, 4)}…`),
        );
        expect(found).toEqual([]);
        // Viewer routes are logged with their tag replaced, on every line of the whole run.
        const shareLines = logs.split("\n").filter((line) => line.includes("/api/v1/share/"));
        expect(shareLines.length).toBeGreaterThan(0);
        expect(shareLines.filter((line) => /\/api\/v1\/share\/(?!\{tag\})/.test(line))).toEqual([]);
        await testInfo.attach("api.log", {
          path: path.join(RUN_DIR, "logs", "containers", "api.log"),
          contentType: "text/plain",
        });
        await snap("owner-after-flow");
      });
    } finally {
      await viewerActor.context.close();
    }
  });

  test("07 While the file storage is down every instance reports not ready yet keeps answering, and vaults and text still work; once storage is back every instance is ready again without a restart", async ({
    browser,
    newApi,
  }) => {
    test.setTimeout(180_000);
    const owner = await apiOwner(browser, newApi);
    await stopStorage();
    try {
      await test.step("Both instances: readiness 503, liveness 200", async () => {
        for (const instance of MAIN_INSTANCES) {
          await expect.poll(() => readiness(instance), { timeout: 30_000 }).toBe(503);
          expect(await liveness(instance)).toBe(200);
        }
      });
      await test.step("A vault with a text block is created and read: only files need the storage", async () => {
        const vault = await owner.createVault();
        await owner.addItem(vault.id);
        const read = await owner.api.get(`/api/v1/vaults/${vault.id}`, {
          headers: { Cookie: owner.cookie },
        });
        expect(read.status()).toBe(200);
      });
    } finally {
      await startStorage();
    }
    await test.step("Storage back: both instances are ready again, and neither was restarted", async () => {
      for (const instance of MAIN_INSTANCES) expect(await readiness(instance)).toBe(200);
      const logs = await apiLogs();
      expect(logs).toContain("dependency unavailable");
    });
  });

  test("06 Over the whole run, no screen broke the Content-Security-Policy or loaded anything from another origin", async ({
    page,
    takeSecurityFindings,
    snap,
  }) => {
    await test.step("The watch catches a violation and an off-origin request when one happens", async () => {
      await page.goto("/v");
      await expect(page.getByRole("heading", { name: "Open a vault" })).toBeVisible();
      // An inline style and a request to another origin from the page: the CSP refuses both (the
      // fetch never leaves — connect-src 'self'), and the watch records them as violations.
      await page.evaluate(() => {
        const style = document.createElement("style");
        style.textContent = "body { outline: 1px solid red; }";
        document.head.appendChild(style);
        void fetch("https://example.invalid/probe").catch(() => undefined);
      });
      const kinds = new Set<string>();
      const drain = () => {
        for (const finding of takeSecurityFindings()) kinds.add(finding.kind);
        return [...kinds].sort();
      };
      await expect.poll(drain, { timeout: 10_000 }).toEqual(["csp"]);
      await snap("probe");
      // What the CSP cannot stop — a navigation to another origin — is caught by the request watch.
      await page.goto("https://example.invalid/probe").catch(() => undefined);
      await expect.poll(drain, { timeout: 10_000 }).toEqual(["csp", "off-origin"]);
    });

    await test.step("Every scenario of the run was watched and none recorded a finding", async () => {
      const lines = (await readFile(path.join(RUN_DIR, "security", "tests.jsonl"), "utf8"))
        .trim()
        .split("\n")
        .map(
          (line) => JSON.parse(line) as { title: string; contexts: number; findings: unknown[] },
        );
      const browserScenarios = lines.filter((l) => l.contexts > 0);
      expect(lines.length).toBeGreaterThan(100);
      expect(browserScenarios.length).toBeGreaterThan(50);
      expect(lines.filter((l) => l.findings.length > 0).map((l) => l.title)).toEqual([]);
    });
  });
});
