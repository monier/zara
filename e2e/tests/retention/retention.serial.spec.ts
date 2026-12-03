import type { Page } from "@playwright/test";
import * as allure from "allure-js-commons";
import {
  ADMIN,
  CSRF,
  apiRegistration,
  newClientAddress,
  uniqueEmail,
} from "../../helpers/accounts";
import { AdminApi, DEFAULT_SETTINGS, adminApi, newActor } from "../../helpers/admin";
import { BASE_URL } from "../../helpers/artifacts";
import { query } from "../../helpers/db";
import {
  FileApi,
  chunkFiles,
  chunkLength,
  fileContent,
  randomChunk,
  vaultHasChunks,
} from "../../helpers/files";
import { chunkKey, putObject } from "../../helpers/storage";
import {
  JobsApi,
  accountExists,
  expireVault,
  expiryJobs,
  waitExpiryJobDone,
  insertScheduledTick,
  insertStrandedRun,
  setInactiveFor,
  shiftVaultBack,
  vaultRowExists,
} from "../../helpers/jobs";
import { ApiViewer, b64url, openSse } from "../../helpers/sharing";
import { apiOwner, browserOwner, type OwnerApi } from "../../helpers/vaults";
import { expect, snapPage, test } from "../../fixtures/test";
import { AuthPage } from "../../pages/AuthPage";
import { JobsPage } from "../../pages/JobsPage";
import { OwnerPage } from "../../pages/OwnerPage";
import { SettingsPage } from "../../pages/SettingsPage";
import { VaultPage } from "../../pages/VaultPage";
import { ViewerPage } from "../../pages/ViewerPage";

// The retention jobs remove instance-wide state (every expired vault, every inactive account), and
// these scenarios count what a run removed: they run in the `instance-wide` project, alone. Counting
// scenarios pause the vault job's schedule first (so no scheduled run takes their rows) and resume
// it at the end. No scenario waits real minutes or days: time is moved by setting the timestamps of
// the rows it created; runs are started with "Run now".

const PEER_URL = process.env.E2E_PEER_URL ?? "http://api-peer:8080";

test.describe.configure({ mode: "serial" });

/** Signs the administrator in through the screen in `page`. */
async function signInAsAdmin(page: Page): Promise<void> {
  await new AuthPage(page).signIn(ADMIN.email, ADMIN.password);
  await expect(new OwnerPage(page).vaultsHeading).toBeVisible({ timeout: 20_000 });
}

/** Presses Tab until `target` has focus — keyboard only — failing after `max` presses. */
async function tabTo(page: Page, target: ReturnType<Page["locator"]>, max = 60): Promise<void> {
  for (let i = 0; i < max; i++) {
    if (await target.evaluate((el) => el === document.activeElement)) return;
    await page.keyboard.press("Tab");
  }
  throw new Error("target never received focus with Tab");
}

/** A file item with its first chunk stored, through the API. */
async function fileWithChunk(owner: OwnerApi, vaultId: string): Promise<string> {
  const files = new FileApi(owner);
  const size = 1000;
  const id = await files.createOk(vaultId, size);
  const put = await files.put(vaultId, id, 0, randomChunk(size, 0));
  expect(put.status).toBe(200);
  expect(chunkLength(size, 0)).toBeGreaterThan(0);
  return id;
}

/** The run id of the page's "Run #N started." notice. */
async function startedRunId(jobs: JobsPage): Promise<number> {
  await expect(jobs.notice).toHaveText(/Run #\d+ started\./);
  return Number(/#(\d+)/.exec((await jobs.notice.textContent()) ?? "")?.[1]);
}

test.describe("Retention — the jobs and their administration @ui @api", () => {
  test.beforeEach(async () => {
    await allure.epic("Scenarios");
    await allure.feature("Retention");
  });

  test("04 A vault past its expiry disappears for its owner; the viewer on the page is moved to the unavailable screen; rows and chunks are gone; the run shows its count", async ({
    page,
    browser,
    newApi,
    snap,
  }, testInfo) => {
    test.setTimeout(150_000);
    const jobs = new JobsApi(await adminApi(browser, await newApi()));
    await jobs.withVaultJobPaused(async () => {
      const vaults = new VaultPage(page);
      let serverId = "";
      let link = "";
      let password = "";
      await test.step("An owner's vault holds text and a file", async () => {
        await browserOwner(page, browser, newApi);
        serverId = await vaults.create();
        await vaults.editor(1).click();
        await page.keyboard.type("Retention notes");
        await vaults.saved();
        await vaults.fileInput.setInputFiles([
          {
            name: "kilo.bin",
            mimeType: "application/octet-stream",
            buffer: fileContent(3000, "kilo"),
          },
        ]);
        link = (await vaults.shareLink.textContent()) ?? "";
        password = (await vaults.sharePassword.textContent()) ?? "";
      });

      const viewerActor = await newActor(browser, testInfo, "viewer");
      const viewer = new ViewerPage(viewerActor.page);
      await test.step("A viewer has it open, file included", async () => {
        await viewer.goto(link);
        await viewer.enter(password);
        await expect(viewer.block(1)).toHaveText("Retention notes", { timeout: 15_000 });
        await expect(viewer.download("kilo.bin")).toBeVisible({ timeout: 20_000 });
        expect(await vaultHasChunks(serverId)).toBe(true);
      });

      await test.step("Its time comes: the owner's list no longer shows it", async () => {
        await expireVault(serverId);
        await page.goto("/");
        await expect(new OwnerPage(page).vaultsHeading).toBeVisible();
        await expect(vaults.rows).toHaveCount(0);
        await snap("owner-list-after-expiry");
      });

      const adminActor = await newActor(browser, testInfo, "admin");
      const jobsPage = new JobsPage(adminActor.page);
      let runId = 0;
      await test.step("The SuperAdmin runs vault retention from the Jobs page", async () => {
        await signInAsAdmin(adminActor.page);
        await jobsPage.open();
        await jobsPage.runNow("Vault retention").click();
        runId = await startedRunId(jobsPage);
        await expect(jobsPage.run(runId).getByTestId("run-status")).toHaveText("Succeeded", {
          timeout: 20_000,
        });
        await expect(jobsPage.run(runId).getByTestId("run-removed")).toHaveText(
          /^1 vault, 0 abandoned uploads/,
        );
        await expect(jobsPage.run(runId)).toContainText("Vault retention — delete expired vaults");
        await snapPage(adminActor.page, testInfo, 2, "jobs-history");
      });

      await test.step("The viewer was moved to the unavailable screen", async () => {
        await expect(viewer.unavailable).toBeVisible({ timeout: 15_000 });
        await snapPage(viewerActor.page, testInfo, 3, "viewer-unavailable");
      });

      await test.step("Rows and chunks are gone; the run's record says one vault", async () => {
        expect(await vaultRowExists(serverId)).toBe(false);
        expect(
          await query("SELECT 1 FROM vault_items WHERE vault_id = $1", [serverId]),
        ).toHaveLength(0);
        expect(await vaultHasChunks(serverId)).toBe(false);
        const run = await jobs.run(runId);
        expect(run.removed.vaults).toBe(1);
        expect(run.trigger).toBe("manual");
      });
      await viewerActor.context.close();
      await adminActor.context.close();
    });
  });

  test("05 No vault outlives 7 days: at the longest lifetime, with its expiry pushed to the limit again and again, it is gone at creation + 7 days", async ({
    browser,
    newApi,
  }) => {
    const admin = await adminApi(browser, await newApi());
    const jobs = new JobsApi(admin);
    expect((await admin.settings()).vault.maxLifetimeHours).toBe(168);
    const owner = await apiOwner(browser, newApi, admin);
    const vault = await owner.createVault({ expiresInHours: 168 });
    const ceiling = Date.parse(vault.maxExpiresAt);
    expect(ceiling - Date.parse(vault.createdAt)).toBe(168 * 3600 * 1000);

    await test.step("The expiry can be set to the ceiling again and again, never past it", async () => {
      for (let i = 0; i < 3; i++) {
        const ok = await owner.call("PUT", `/api/v1/vaults/${vault.id}`, {
          encName: vault.encName,
          expiresAt: new Date(ceiling).toISOString(),
        });
        expect(ok.status(), await ok.text()).toBe(200);
      }
      const past = await owner.call("PUT", `/api/v1/vaults/${vault.id}`, {
        encName: vault.encName,
        expiresAt: new Date(ceiling + 60_000).toISOString(),
      });
      expect(past.status()).toBe(422);
      expect((await past.json()).code).toBe("LIFETIME_TOO_LONG");
    });

    await jobs.withVaultJobPaused(async () => {
      await test.step("One minute before creation + 7 days it is still there after a run", async () => {
        await shiftVaultBack(vault.id, "167 hours 59 minutes");
        const extend = await owner.call("PUT", `/api/v1/vaults/${vault.id}`, {
          encName: vault.encName,
          expiresAt: new Date(Date.now() + 3600_000).toISOString(),
        });
        expect(extend.status(), "no extension past creation + 7 days").toBe(422);
        const run = await jobs.runToEnd("vault-retention");
        expect(run.removed.vaults ?? 0).toBe(0);
        expect((await owner.call("GET", `/api/v1/vaults/${vault.id}`)).status()).toBe(200);
      });

      await test.step("Past creation + 7 days it is unreachable at once, and the next run removes it", async () => {
        await shiftVaultBack(vault.id, "2 minutes");
        expect((await owner.call("GET", `/api/v1/vaults/${vault.id}`)).status()).toBe(404);
        const run = await jobs.runToEnd("vault-retention");
        expect(run.removed.vaults).toBe(1);
        expect(await vaultRowExists(vault.id)).toBe(false);
      });
    });
  });

  test("06 An account inactive for 90 days is removed with its vaults and chunks; an inactive SuperAdmin and a user promoted to SuperAdmin are not", async ({
    browser,
    newApi,
  }) => {
    test.setTimeout(90_000);
    const admin = await adminApi(browser, await newApi());
    const jobs = new JobsApi(admin);
    const idle = await apiOwner(browser, newApi, admin);
    const vault = await idle.createVault();
    await fileWithChunk(idle, vault.id);
    const stream = await openSse(BASE_URL, `/api/v1/vaults/${vault.id}/events`, idle.cookie);
    const never = uniqueEmail("never-signed-in");
    const recent = uniqueEmail("recent");
    const superIdle = uniqueEmail("idle-superadmin");
    await admin.create(never);
    await admin.create(recent);
    await admin.create(superIdle, "SuperAdmin");
    const promoted = await apiOwner(browser, newApi, admin);
    await admin.update(promoted.email, { role: "SuperAdmin" });

    await test.step("Time passes: 91 days without a sign-in (89 for one account)", async () => {
      await setInactiveFor(idle.email, 91);
      await setInactiveFor(never, 91, true);
      await setInactiveFor(superIdle, 91);
      await setInactiveFor(promoted.email, 91);
      await setInactiveFor(recent, 89);
    });

    await test.step("The account job removes the idle and the never-signed-in accounts only", async () => {
      const run = await jobs.runToEnd("account-retention");
      expect(run.name).toBe("Account retention — delete accounts inactive for 90 days");
      expect(run.removed.accounts).toBe(2);
      expect(run.removed.vaults).toBe(1);
      expect(await accountExists(idle.email)).toBe(false);
      expect(await accountExists(never)).toBe(false);
      expect(await accountExists(recent)).toBe(true);
      expect(await accountExists(superIdle), "an inactive SuperAdmin is kept").toBe(true);
      expect(await accountExists(promoted.email), "a promoted user is kept").toBe(true);
      expect(await accountExists(ADMIN.email)).toBe(true);
    });

    await test.step("Its vault went with it: rows, chunks, and a vault.gone on the open stream", async () => {
      expect(await vaultRowExists(vault.id)).toBe(false);
      expect(await vaultHasChunks(vault.id)).toBe(false);
      expect(await stream.waitFor((e) => e.event === "vault.gone")).toBeDefined();
      await stream.close();
    });
    // Leave the instance with one SuperAdmin as later scenarios expect.
    for (const email of [superIdle, promoted.email]) {
      const user = await admin.user(email);
      await admin.call("DELETE", `/api/v1/admin/users/${user.id}`);
    }
  });

  test("07 A registration still pending after 90 days is removed; a newer one stays", async ({
    browser,
    newApi,
  }) => {
    const jobs = new JobsApi(await adminApi(browser, await newApi()));
    const old = uniqueEmail("pending-old");
    const fresh = uniqueEmail("pending-fresh");
    for (const email of [old, fresh]) {
      const api = await newApi({ clientAddress: newClientAddress() });
      const response = await api.post("/api/v1/auth/register", {
        headers: CSRF,
        data: apiRegistration(email).body,
      });
      expect(response.status()).toBe(201);
    }
    await setInactiveFor(old, 91, true);
    await setInactiveFor(fresh, 89, true);
    const run = await jobs.runToEnd("account-retention");
    expect(run.removed.registrations).toBe(1);
    expect(await accountExists(old)).toBe(false);
    expect(await accountExists(fresh)).toBe(true);
  });

  test("08 Run now starts one run however often it is pressed; a paused job does not run on schedule, and an expired vault stays unreachable meanwhile", async ({
    page,
    browser,
    newApi,
    snap,
  }) => {
    test.setTimeout(120_000);
    const admin = await adminApi(browser, await newApi());
    const jobs = new JobsApi(admin);
    const peer = new JobsApi(new AdminApi(await newApi({ baseURL: PEER_URL }), admin.cookie));
    const jobsPage = new JobsPage(page);
    await signInAsAdmin(page);
    await jobsPage.open();
    try {
      await test.step("Pausing on the page is what every instance sees", async () => {
        await jobsPage.toggle("Vault retention").click();
        await expect(jobsPage.toggle("Vault retention")).not.toBeChecked();
        await expect(jobsPage.card("Vault retention").getByTestId("next-run")).toHaveText("paused");
        expect((await peer.definition("vault-retention")).enabled).toBe(false);
        expect((await peer.definition("vault-retention")).nextRunAt).toBeNull();
        await jobs.waitIdle("vault-retention");
        await jobs.sweepLeftovers();
        await snap("vault-job-paused");
      });

      const owner = await apiOwner(browser, newApi, admin);
      const tag = b64url(16);
      const verifier = b64url(32);
      const vault = await owner.createVault({ tag, verifier });
      const viewer = await ApiViewer.create(newApi, tag);
      await test.step("A viewer opens the vault, then its time comes", async () => {
        await viewer.greet();
        expect((await viewer.unlock(verifier)).status()).toBe(200);
        expect((await viewer.read()).status()).toBe(200);
        await expireVault(vault.id);
      });

      await test.step("A scheduled tick while paused does nothing; the vault is stored but unreachable", async () => {
        const tick = await insertScheduledTick("vault-retention");
        const run = await jobs.waitRun(tick, "skipped");
        expect(run.trigger).toBe("schedule");
        expect(await vaultRowExists(vault.id)).toBe(true);
        expect((await owner.call("GET", `/api/v1/vaults/${vault.id}`)).status()).toBe(404);
        expect((await viewer.read()).status()).toBe(404);
        expect((await viewer.hello()).status()).toBe(404);
        await jobsPage.open();
        await expect(jobsPage.run(tick).getByTestId("run-status")).toHaveText("Skipped (paused)");
      });

      await test.step("Run now on both instances at once: one run", async () => {
        const [a, b] = await Promise.all([
          jobs.runNow("vault-retention"),
          peer.runNow("vault-retention"),
        ]);
        expect(a.run.id).toBe(b.run.id);
        const run = await jobs.waitRun(a.run.id);
        expect(run.removed.vaults, "Run now runs a paused job").toBe(1);
        expect(await vaultRowExists(vault.id)).toBe(false);
      });

      await test.step("Pressing Run now twice on the page: one run", async () => {
        const before = (await jobs.runs())[0].id;
        await jobsPage.runNow("Vault retention").dblclick();
        const id = await startedRunId(jobsPage);
        await jobs.waitRun(id);
        const created = (await jobs.runs()).filter(
          (r) => r.id > before && r.job === "vault-retention",
        );
        expect(created.map((r) => r.id)).toEqual([id]);
        await expect(jobsPage.runNow("Vault retention")).toHaveText("Run now", { timeout: 10_000 });
        await snap("one-run");
      });
    } finally {
      await jobs.setEnabled("vault-retention", true);
    }
    await jobsPage.open();
    await expect(jobsPage.toggle("Vault retention")).toBeChecked();
    await expect(jobsPage.card("Vault retention").getByTestId("next-run")).not.toHaveText("paused");
  });

  test("09 Changing the retention days in Settings changes the next run's behaviour and its name", async ({
    page,
    browser,
    newApi,
    snap,
  }) => {
    test.setTimeout(90_000);
    const admin = await adminApi(browser, await newApi());
    const jobs = new JobsApi(admin);
    const member = uniqueEmail("away-45-days");
    await admin.create(member);
    await setInactiveFor(member, 45);
    try {
      await test.step("At 90 days, an account away for 45 days is kept", async () => {
        const run = await jobs.runToEnd("account-retention");
        expect(run.name).toBe("Account retention — delete accounts inactive for 90 days");
        expect(await accountExists(member)).toBe(true);
      });

      await test.step("The SuperAdmin sets 30 days in the Retention card", async () => {
        await signInAsAdmin(page);
        const settings = new SettingsPage(page);
        await settings.open();
        const days = settings.accountRetention;
        await expect(days).toHaveValue("90");
        await days.fill("30");
        await settings.save.click();
        await expect(settings.saved).toBeVisible();
        expect((await admin.settings()).accounts.retentionDays).toBe(30);
        await snap("retention-30-days");
      });

      await test.step("The Jobs page announces it, and the next run applies it and says so", async () => {
        const jobsPage = new JobsPage(page);
        await jobsPage.open();
        await expect(jobsPage.card("Account retention")).toContainText("not signed in for 30 days");
        await jobs.waitIdle("account-retention");
        await jobsPage.runNow("Account retention").click();
        const id = await startedRunId(jobsPage);
        await expect(jobsPage.run(id).getByTestId("run-status")).toHaveText("Succeeded", {
          timeout: 20_000,
        });
        await expect(jobsPage.run(id)).toContainText(
          "Account retention — delete accounts inactive for 30 days",
        );
        expect(await accountExists(member)).toBe(false);
        await snap("run-30-days");
      });
    } finally {
      await admin.putSettings(DEFAULT_SETTINGS);
    }
  });

  test("10 A run cut by an instance that stopped is finished by a live instance, without removing anything twice", async ({
    browser,
    newApi,
  }) => {
    test.setTimeout(150_000);
    const admin = await adminApi(browser, await newApi());
    const jobs = new JobsApi(admin);
    await jobs.withVaultJobPaused(async () => {
      const owner = await apiOwner(browser, newApi, admin);
      const vaults = [
        await owner.createVault(),
        await owner.createVault(),
        await owner.createVault(),
      ];
      for (const v of vaults) await fileWithChunk(owner, v.id);
      const streams = await Promise.all(
        vaults
          .slice(1)
          .map((v) => openSse(PEER_URL, `/api/v1/vaults/${v.id}/events`, owner.cookie)),
      );
      let id = 0;
      await test.step("An instance died mid-run: it had removed the first vault's rows (not yet its chunks) and recorded one vault", async () => {
        for (const v of vaults) await expireVault(v.id);
        await query("DELETE FROM vaults WHERE id = $1", [vaults[0].id]);
        expect(await vaultHasChunks(vaults[0].id)).toBe(true);
        id = await insertStrandedRun("vault-retention", {
          name: "Vault retention — delete expired vaults",
          removed: { vaults: 1 },
        });
        expect((await jobs.run(id)).status).toBe("running");
      });

      await test.step("A live instance takes the run over and finishes it", async () => {
        const run = await jobs.waitRun(id, "succeeded", 120_000);
        expect(run.removed.vaults, "the one before the stop plus the two after").toBe(3);
        expect(run.removed.orphanVaultChunks, "the first vault's chunks, left behind").toBe(1);
        for (const v of vaults) {
          expect(await vaultRowExists(v.id)).toBe(false);
          expect(await vaultHasChunks(v.id)).toBe(false);
        }
      });

      await test.step("Each remaining vault was announced gone exactly once; a new run finds nothing", async () => {
        for (const stream of streams) {
          expect(await stream.waitFor((e) => e.event === "vault.gone")).toBeDefined();
          expect(stream.events.filter((e) => e.event === "vault.gone")).toHaveLength(1);
          await stream.close();
        }
        const again = await jobs.runToEnd("vault-retention");
        expect(again.removed.vaults ?? 0).toBe(0);
        expect(again.removed.orphanVaultChunks ?? 0).toBe(0);
      });
    });
  });

  test("11 The Jobs page works with the keyboard alone and passes the accessibility checks", async ({
    page,
    browser,
    newApi,
    snap,
    expectAccessible,
  }) => {
    const jobs = new JobsApi(await adminApi(browser, await newApi()));
    const jobsPage = new JobsPage(page);
    await signInAsAdmin(page);
    try {
      await test.step("Reach Jobs from the header with the keyboard", async () => {
        const link = page.getByRole("link", { name: "Jobs" });
        await tabTo(page, link);
        await page.keyboard.press("Enter");
        await expect(jobsPage.heading).toBeVisible();
        await jobsPage.cards.first().waitFor();
      });

      await test.step("Pause and resume with the space bar", async () => {
        const toggle = jobsPage.toggle("Vault retention");
        await tabTo(page, toggle);
        await page.keyboard.press("Space");
        await expect(toggle).not.toBeChecked();
        await expect(jobsPage.card("Vault retention").getByTestId("next-run")).toHaveText("paused");
        await page.keyboard.press("Space");
        await expect(toggle).toBeChecked();
      });

      await test.step("Run now with Enter, then open the run's page from the history", async () => {
        await jobs.waitIdle("account-retention");
        await tabTo(page, jobsPage.runNow("Account retention"));
        await page.keyboard.press("Enter");
        const id = await startedRunId(jobsPage);
        await expect(jobsPage.run(id).getByTestId("run-status")).toHaveText("Succeeded", {
          timeout: 20_000,
        });
        await expectAccessible(page);
        await snap("jobs-page");
        await tabTo(page, page.getByRole("link", { name: `Open run ${id}` }), 120);
        await page.keyboard.press("Enter");
        await expect(page.getByRole("heading", { level: 1, name: `Run #${id}` })).toBeVisible();
        await expect(page.getByTestId("run-detail-removed")).toContainText("0 accounts");
        await expectAccessible(page);
        await snap("run-page");
      });
    } finally {
      await jobs.setEnabled("vault-retention", true);
    }
  });

  test("15 The vault retention card shows the hourly sweep; pausing it also pauses deletion at expiry, and the sweep still takes the vault", async ({
    page,
    browser,
    newApi,
    snap,
  }) => {
    test.setTimeout(120_000);
    const admin = await adminApi(browser, await newApi());
    const jobs = new JobsApi(admin);
    const jobsPage = new JobsPage(page);
    await signInAsAdmin(page);
    await jobsPage.open();
    const card = jobsPage.card("Vault retention");
    await test.step("The card says every hour, the next run is at a full hour, and explains the deletion at expiry", async () => {
      await expect(card).toContainText("Every hour");
      await expect(card).toContainText("Deletes each vault the moment it expires");
      const next = (await jobs.definition("vault-retention")).nextRunAt ?? "";
      expect(new Date(next).getUTCMinutes()).toBe(0);
      expect(new Date(next).getUTCSeconds()).toBe(0);
      expect(Date.parse(next) - Date.now()).toBeLessThanOrEqual(3600_000);
      await snap("hourly-card");
    });

    const owner = await apiOwner(browser, newApi, admin);
    const vault = await owner.createVault();
    try {
      await test.step("Paused: the vault's own job comes at its expiry and does nothing", async () => {
        await jobsPage.toggle("Vault retention").click();
        await expect(jobsPage.toggle("Vault retention")).not.toBeChecked();
        await jobs.waitIdle("vault-retention");
        await jobs.sweepLeftovers();
        const response = await owner.call("PUT", `/api/v1/vaults/${vault.id}`, {
          encName: vault.encName,
          expiresAt: new Date(Date.now() + 5_000).toISOString(),
        });
        expect(response.status(), await response.text()).toBe(200);
        const id = await waitExpiryJobDone(vault.id);
        const run = await jobs.waitRun(id, "skipped");
        expect(run.trigger).toBe("schedule");
        expect(await vaultRowExists(vault.id), "kept while paused").toBe(true);
        expect(
          (await owner.call("GET", `/api/v1/vaults/${vault.id}`)).status(),
          "but unreachable",
        ).toBe(404);
        await jobsPage.open();
        await expect(jobsPage.run(id)).toContainText(
          `Vault expiry — delete vault ${vault.id.slice(0, 8)}`,
        );
        await expect(jobsPage.run(id).getByTestId("run-status")).toHaveText("Skipped (paused)");
        await snap("expiry-run-skipped");
      });

      await test.step("The sweep (Run now, before resuming so no hourly tick competes) removes it", async () => {
        const run = await jobs.runToEnd("vault-retention");
        expect(run.removed.vaults, "the one vault its own job left while paused").toBe(1);
        expect(await vaultRowExists(vault.id)).toBe(false);
        expect(await expiryJobs(vault.id), "no job waits for a deleted vault").toHaveLength(1);
      });
    } finally {
      await jobs.setEnabled("vault-retention", true);
    }
  });

  test("16 Chunks left in storage for a file that no longer exists, inside a vault that still does, are removed by the next vault run and counted; the vault's other files keep theirs", async ({
    browser,
    newApi,
  }) => {
    test.setTimeout(150_000);
    const admin = await adminApi(browser, await newApi());
    const jobs = new JobsApi(admin);
    await jobs.withVaultJobPaused(async () => {
      const owner = await apiOwner(browser, newApi, admin);
      const vault = await owner.createVault();
      const kept = await fileWithChunk(owner, vault.id);
      const gone = crypto.randomUUID();
      await test.step("A removal that failed earlier left a file's chunks behind: its row is gone, its chunks are not", async () => {
        await putObject(chunkKey(vault.id, gone, 0), randomChunk(1000, 0));
        await putObject(chunkKey(vault.id, gone, 1), randomChunk(1000, 0));
        expect(await chunkFiles(vault.id, gone)).toEqual(["0", "1"]);
      });
      await test.step("The vault run removes them and counts one file's chunks; the live file keeps its chunk", async () => {
        const run = await jobs.runToEnd("vault-retention");
        expect(run.removed.orphanItemChunks, "the departed file's chunks").toBe(1);
        expect(await chunkFiles(vault.id, gone)).toEqual([]);
        expect(await chunkFiles(vault.id, kept)).toEqual(["0"]);
        expect(await vaultRowExists(vault.id)).toBe(true);
      });
      await test.step("A new run finds nothing more", async () => {
        const again = await jobs.runToEnd("vault-retention");
        expect(again.removed.orphanItemChunks ?? 0).toBe(0);
      });
    });
  });
});
