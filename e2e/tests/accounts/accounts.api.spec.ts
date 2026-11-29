import * as allure from "allure-js-commons";
import {
  CSRF,
  apiRegistration,
  newClientAddress,
  sessionCookie,
  uniqueEmail,
} from "../../helpers/accounts";
import { adminApi } from "../../helpers/admin";
import { RACE_SCHEMA, query } from "../../helpers/db";
import { expect, test } from "../../fixtures/test";

// @api: behaviours no screen can express — simultaneous requests, limits counted across instances,
// and authorisation probed with forged or missing credentials (runner stacks/e2e.md → Choosing the
// surface, the adversarial exception).

const PEER_URL = process.env.E2E_PEER_URL ?? "http://api-peer:8080";
const RACE_URL = process.env.E2E_RACE_URL ?? "http://api-race:8080";

test.describe("Accounts — limits and authorisation @api", () => {
  test.beforeEach(async () => {
    await allure.epic("Scenarios");
    await allure.feature("Accounts");
  });

  test("08 Two first registrations at the same moment make exactly one administrator", async ({
    newApi,
  }) => {
    const first = await newApi({ baseURL: RACE_URL, clientAddress: newClientAddress() });
    const second = await newApi({ baseURL: RACE_URL, clientAddress: newClientAddress() });

    const responses =
      await test.step("Fire both registrations together on an empty instance", async () => {
        const config = await first.get("/api/v1/config");
        expect((await config.json()).data.hasAccounts).toBe(false);
        return Promise.all([
          first.post("/api/v1/auth/register", {
            headers: CSRF,
            data: apiRegistration(uniqueEmail("racer-a")).body,
          }),
          second.post("/api/v1/auth/register", {
            headers: CSRF,
            data: apiRegistration(uniqueEmail("racer-b")).body,
          }),
        ]);
      });

    await test.step("One became the administrator, the other waits for approval", async () => {
      expect(responses.map((r) => r.status())).toEqual([201, 201]);
      const accounts = await Promise.all(responses.map(async (r) => (await r.json()).data.account));
      expect(accounts.map((a) => `${a.role}/${a.status}`).sort()).toEqual([
        "Standard/pending",
        "SuperAdmin/active",
      ]);
      const rows = await query<{ role_code: string; n: string }>(
        "SELECT role_code, count(*) AS n FROM users GROUP BY role_code ORDER BY role_code",
        [],
        RACE_SCHEMA,
      );
      expect(rows.map((r) => [r.role_code, Number(r.n)])).toEqual([
        ["Standard", 1],
        ["SuperAdmin", 1],
      ]);
    });
  });

  test("09 The sixth registration from one address within an hour is refused, also by another instance", async ({
    newApi,
    clientAddress,
  }) => {
    const main = await newApi({ clientAddress });
    const peer = await newApi({ baseURL: PEER_URL, clientAddress });

    await test.step("Five registrations from one address are accepted", async () => {
      for (let i = 0; i < 5; i += 1) {
        const response = await main.post("/api/v1/auth/register", {
          headers: CSRF,
          data: apiRegistration(uniqueEmail(`limit${i}`)).body,
        });
        expect(response.status(), `registration ${i + 1}`).toBe(201);
      }
    });

    await test.step("The sixth is refused by an instance that never saw the first five", async () => {
      const response = await peer.post("/api/v1/auth/register", {
        headers: CSRF,
        data: apiRegistration(uniqueEmail("limit5")).body,
      });
      expect(response.status()).toBe(429);
      expect(await response.json()).toMatchObject({ status: "Error", code: "TOO_MANY_REQUESTS" });
    });

    await test.step("The first instance refuses it too", async () => {
      const response = await main.post("/api/v1/auth/register", {
        headers: CSRF,
        data: apiRegistration(uniqueEmail("limit6")).body,
      });
      expect(response.status()).toBe(429);
    });

    await test.step("Another address is not affected", async () => {
      const other = await newApi({ baseURL: PEER_URL, clientAddress: newClientAddress() });
      const response = await other.post("/api/v1/auth/register", {
        headers: CSRF,
        data: apiRegistration(uniqueEmail("other")).body,
      });
      expect(response.status()).toBe(201);
    });

    await test.step("The address is counted only as a keyed hash", async () => {
      const rows = await query<{ n: string }>(
        "SELECT count(*) AS n FROM rate_events WHERE position($1::bytea in key_hash) > 0",
        [Buffer.from(clientAddress)],
      );
      expect(Number(rows[0].n)).toBe(0);
    });
  });

  test("10 Only an administrator reaches the administration: a standard member, a pending registration, a forged session and a missing anti-forgery header are refused", async ({
    browser,
    newApi,
  }) => {
    const member = await newApi({ clientAddress: newClientAddress() });
    const waiting = await newApi({ clientAddress: newClientAddress() });
    const stranger = await newApi({ clientAddress: newClientAddress() });

    const memberCookie = await test.step("A standard member signs in", async () => {
      const email = uniqueEmail("member");
      const registration = apiRegistration(email);
      const register = await member.post("/api/v1/auth/register", {
        headers: CSRF,
        data: registration.body,
      });
      expect(register.status()).toBe(201);
      const id = (await register.json()).data.account.id as string;
      const admin = await adminApi(browser, await newApi());
      expect((await admin.call("POST", `/api/v1/admin/users/${id}/approve`)).status()).toBe(200);
      const login = await member.post("/api/v1/auth/login", {
        headers: CSRF,
        data: { email, authKey: registration.authKey },
      });
      expect(login.status()).toBe(200);
      expect((await login.json()).data.account).toMatchObject({
        role: "Standard",
        status: "active",
        permissions: ["Vault-Read", "Vault-Write"],
      });
      return sessionCookie(login);
    });

    await test.step("The standard member is forbidden the administration", async () => {
      const response = await member.get("/api/v1/admin/users", {
        headers: { Cookie: memberCookie },
      });
      expect(response.status()).toBe(403);
      expect(await response.json()).toEqual({
        status: "Error",
        code: "FORBIDDEN",
        message: "You do not have access to this.",
        data: null,
      });
    });

    await test.step("A pending registration is forbidden the administration", async () => {
      const register = await waiting.post("/api/v1/auth/register", {
        headers: CSRF,
        data: apiRegistration(uniqueEmail("waiting")).body,
      });
      expect((await register.json()).data.account.status).toBe("pending");
      const response = await waiting.get("/api/v1/admin/users", {
        headers: { Cookie: sessionCookie(register) },
      });
      expect(response.status()).toBe(403);
    });

    await test.step("No session, or a forged one, is asked to sign in", async () => {
      expect((await stranger.get("/api/v1/admin/users")).status()).toBe(401);
      const forged = await stranger.get("/api/v1/admin/users", {
        headers: { Cookie: "zara_session=AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA" },
      });
      expect(forged.status()).toBe(401);
      expect(await forged.json()).toMatchObject({ code: "UNAUTHORIZED" });
    });

    await test.step("A write without the anti-forgery header is refused and changes nothing", async () => {
      const response = await member.post("/api/v1/auth/logout", {
        headers: { Cookie: memberCookie },
      });
      expect(response.status()).toBe(403);
      expect(
        (await member.get("/api/v1/auth/me", { headers: { Cookie: memberCookie } })).status(),
      ).toBe(200);
    });

    await test.step("A registration carrying a password field is refused", async () => {
      const response = await stranger.post("/api/v1/auth/register", {
        headers: CSRF,
        data: { ...apiRegistration(uniqueEmail("plain")).body, password: "correct horse battery" },
      });
      expect(response.status()).toBe(400);
    });
  });
});
