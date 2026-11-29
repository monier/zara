import * as allure from "allure-js-commons";
import { CSRF } from "../../helpers/accounts";
import { AdminApi, adminApi } from "../../helpers/admin";
import { JOB_ROUTES, JobsApi } from "../../helpers/jobs";
import { apiOwner } from "../../helpers/vaults";
import { expect, test } from "../../fixtures/test";

// Job routes need Global-ReadWrite; "Run now" pressed on two instances at once yields one run.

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
    await main.waitIdle("account-retention");

    const [a, b] = await test.step("Both instances are asked at once", () =>
      Promise.all([main.runNow("account-retention"), peer.runNow("account-retention")]));
    expect(a.run.id, "the same run on both instances").toBe(b.run.id);
    expect([a.alreadyRunning, b.alreadyRunning].filter((x) => !x)).toHaveLength(1);

    const run = await main.waitRun(a.run.id);
    expect(run.trigger).toBe("manual");
    expect(run.name).toBe("Account retention — delete accounts inactive for 90 days");
    expect(run.removed).toBeDefined();
    const runs = await peer.runs();
    expect(runs.filter((r) => r.id === a.run.id)).toHaveLength(1);
  });
});
