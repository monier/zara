import * as allure from "allure-js-commons";
import { CSRF } from "../../helpers/accounts";
import { AdminApi, adminApi } from "../../helpers/admin";
import { BASE_URL } from "../../helpers/artifacts";
import { query } from "../../helpers/db";
import { FileApi, randomChunk, vaultHasChunks } from "../../helpers/files";
import {
  JOB_ROUTES,
  JobsApi,
  VAULT_EXPIRY,
  expiryJobs,
  makeExpiryDue,
  storedExpiry,
  vaultRowExists,
  waitExpiryJobDone,
} from "../../helpers/jobs";
import { ApiViewer, b64url, openSse } from "../../helpers/sharing";
import { apiOwner, type OwnerApi } from "../../helpers/vaults";
import { expect, test } from "../../fixtures/test";

// Job routes need Global-ReadWrite; "Run now" pressed on two instances at once yields one run.
// Each vault has its own expiry job, planned with the vault and re-planned with every expiry
// change, which deletes the vault at its expiry with no "Run now".

/** A vault with a stored file chunk, an open owner stream and an unlocked viewer. */
async function watchedVault(owner: OwnerApi, newApi: Parameters<typeof ApiViewer.create>[0]) {
  const tag = b64url(16);
  const verifier = b64url(32);
  const vault = await owner.createVault({ tag, verifier });
  const files = new FileApi(owner);
  const item = await files.createOk(vault.id, 1000);
  expect((await files.put(vault.id, item, 0, randomChunk(1000, 0))).status).toBe(200);
  expect(await vaultHasChunks(vault.id)).toBe(true);
  const viewer = await ApiViewer.create(newApi, tag);
  await viewer.greet();
  expect((await viewer.unlock(verifier)).status()).toBe(200);
  const stream = await openSse(BASE_URL, `/api/v1/vaults/${vault.id}/events`, owner.cookie);
  return { vault, viewer, stream };
}

const PEER_URL = process.env.E2E_PEER_URL ?? "http://api-peer:8080";

test.describe("Retention — job routes @api", () => {
  test.beforeEach(async () => {
    await allure.epic("Scenarios");
    await allure.feature("Retention");
  });

  test("02 A Standard user gets 403 from every job route, and a signed-out request 401", async ({
    browser,
    api,
    newApi,
  }) => {
    const owner = await apiOwner(browser, newApi);
    for (const route of JOB_ROUTES) {
      await test.step(`${route.method} ${route.url}`, async () => {
        const standard = await owner.call(route.method, route.url, route.data);
        expect(standard.status(), "Standard user").toBe(403);
        expect((await standard.json()).code).toBe("FORBIDDEN");
        const anonymous = await api.fetch(route.url, {
          method: route.method,
          headers: route.method === "GET" ? {} : CSRF,
          data: route.data,
        });
        expect(anonymous.status(), "no session").toBe(401);
      });
    }
  });

  test("03 Run now pressed on two instances at the same moment yields one run, recorded with its name", async ({
    browser,
    newApi,
  }) => {
    const admin = await adminApi(browser, await newApi());
    const main = new JobsApi(admin);
    const peer = new JobsApi(new AdminApi(await newApi({ baseURL: PEER_URL }), admin.cookie));
    // A run takes a few milliseconds, so on a busy machine it can end before the other request
    // arrives, and a second run is then right. Every round must therefore be one shared run or two
    // runs that never overlapped, and at least one round must be a shared run.
    const shared = await test.step("Both instances are asked at once", async () => {
      for (let round = 1; round <= 10; round++) {
        await main.waitIdle("account-retention");
        const [a, b] = await Promise.all([
          main.runNow("account-retention"),
          peer.runNow("account-retention"),
        ]);
        if (a.run.id === b.run.id) {
          expect([a.alreadyRunning, b.alreadyRunning].filter((x) => !x)).toHaveLength(1);
          return a;
        }
        expect([a.alreadyRunning, b.alreadyRunning]).toEqual([false, false]);
        const ids = [a.run.id, b.run.id].sort((x, y) => x - y);
        await main.waitRun(ids[0]);
        await main.waitRun(ids[1]);
        const [gap] = await query<{ sequential: boolean }>(
          `SELECT later.created_at >= earlier.finalized_at AS sequential
             FROM river_job earlier, river_job later WHERE earlier.id = $1 AND later.id = $2`,
          ids,
        );
        expect(gap.sequential, "two runs never overlap").toBe(true);
      }
      throw new Error("in 10 rounds, no two requests met the same run");
    });

    const run = await main.waitRun(shared.run.id);
    expect(run.trigger).toBe("manual");
    expect(run.name).toBe("Account retention — delete accounts inactive for 90 days");
    expect(run.removed).toBeDefined();
    const runs = await peer.runs();
    expect(runs.filter((r) => r.id === shared.run.id)).toHaveLength(1);
  });

  test("12 Changing a vault's expiry re-plans its own deletion: one job, at the new time, earlier or later", async ({
    browser,
    newApi,
  }) => {
    const admin = await adminApi(browser, await newApi());
    const jobs = new JobsApi(admin);
    const owner = await apiOwner(browser, newApi, admin);
    const vault = await owner.createVault();

    let first = 0;
    await test.step("Creating the vault planned one job, due at its expiry, naming its row id only", async () => {
      const planned = await expiryJobs(vault.id);
      expect(planned).toHaveLength(1);
      expect(planned[0].state).toBe("scheduled");
      expect(planned[0].scheduledAt.getTime()).toBe((await storedExpiry(vault.id)).getTime());
      expect(planned[0].args, "the row id and nothing else").toEqual({ vaultRowId: vault.id });
      first = planned[0].id;
      const run = await jobs.run(first);
      expect(run.job).toBe(VAULT_EXPIRY);
      expect(run.name).toBe(`Vault expiry — delete vault ${vault.id.slice(0, 8)}`);
      expect(run.status).toBe("queued");
      expect(run.trigger).toBe("schedule");
      expect(Date.parse(run.scheduledAt)).toBe(planned[0].scheduledAt.getTime());
    });

    const steps: [string, number][] = [
      ["earlier", 1],
      ["later", 30],
      ["earlier again", 2],
    ];
    let previous = first;
    for (const [label, hours] of steps) {
      await test.step(`The owner moves the expiry ${label} (${hours} h): exactly one job, at the new time`, async () => {
        const at = new Date(Date.now() + hours * 3600_000);
        const response = await owner.call("PUT", `/api/v1/vaults/${vault.id}`, {
          encName: vault.encName,
          expiresAt: at.toISOString(),
        });
        expect(response.status(), await response.text()).toBe(200);
        const planned = await expiryJobs(vault.id);
        expect(planned, "the earlier job was replaced, not kept").toHaveLength(1);
        expect(planned[0].id).not.toBe(previous);
        expect(planned[0].state).toBe("scheduled");
        expect(planned[0].scheduledAt.getTime()).toBe(at.getTime());
        expect(Date.parse((await jobs.run(planned[0].id)).scheduledAt)).toBe(at.getTime());
        expect((await admin.call("GET", `/api/v1/admin/job-runs/${previous}`)).status()).toBe(404);
        previous = planned[0].id;
      });
    }

    await test.step("A refused change (past the 7-day ceiling) leaves the job as it was", async () => {
      const refused = await owner.call("PUT", `/api/v1/vaults/${vault.id}`, {
        encName: vault.encName,
        expiresAt: new Date(Date.parse(vault.maxExpiresAt) + 60_000).toISOString(),
      });
      expect(refused.status()).toBe(422);
      expect((await expiryJobs(vault.id)).map((j) => j.id)).toEqual([previous]);
    });
  });

  test("13 A vault is deleted by its own job when its time comes, with no Run now: rows, chunks, the owner's stream and the viewer all see it gone", async ({
    browser,
    newApi,
  }) => {
    test.setTimeout(120_000);
    const admin = await adminApi(browser, await newApi());
    const jobs = new JobsApi(admin);
    const owner = await apiOwner(browser, newApi, admin);

    await test.step("The owner sets the expiry a few seconds ahead; the vault's job deletes it then", async () => {
      const { vault, viewer, stream } = await watchedVault(owner, newApi);
      const at = new Date(Date.now() + 6_000);
      const response = await owner.call("PUT", `/api/v1/vaults/${vault.id}`, {
        encName: vault.encName,
        expiresAt: at.toISOString(),
      });
      expect(response.status(), await response.text()).toBe(200);
      const id = await waitExpiryJobDone(vault.id);
      const run = await jobs.waitRun(id);
      expect(run.removed.vaults).toBe(1);
      expect(run.trigger).toBe("schedule");
      expect(run.name).toBe(`Vault expiry — delete vault ${vault.id.slice(0, 8)}`);
      expect(Date.parse(run.startedAt ?? "")).toBeGreaterThanOrEqual(at.getTime() - 1000);
      expect(await vaultRowExists(vault.id)).toBe(false);
      expect(await query("SELECT 1 FROM vault_items WHERE vault_id = $1", [vault.id])).toHaveLength(
        0,
      );
      expect(await vaultHasChunks(vault.id)).toBe(false);
      expect(await stream.waitFor((e) => e.event === "vault.gone", 10_000)).toBeDefined();
      await stream.close();
      expect((await viewer.read()).status()).toBe(404);
      expect((await viewer.hello()).status()).toBe(404);
      expect(
        (await jobs.runs()).map((r) => r.id),
        "the run is in the history",
      ).toContain(id);
    });

    await test.step("A vault moved into the past (with its job) is deleted by that job", async () => {
      const { vault, viewer, stream } = await watchedVault(owner, newApi);
      await makeExpiryDue(vault.id);
      const id = await waitExpiryJobDone(vault.id);
      const run = await jobs.waitRun(id);
      expect(run.removed.vaults).toBe(1);
      expect(await vaultRowExists(vault.id)).toBe(false);
      expect(await vaultHasChunks(vault.id)).toBe(false);
      expect(await stream.waitFor((e) => e.event === "vault.gone", 10_000)).toBeDefined();
      await stream.close();
      expect((await viewer.read()).status()).toBe(404);
      expect(await expiryJobs(vault.id), "one job for the vault, run once").toHaveLength(1);
    });
  });
});
