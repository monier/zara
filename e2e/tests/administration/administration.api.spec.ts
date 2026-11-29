import * as allure from "allure-js-commons";
import {
  CSRF,
  apiRegistration,
  newClientAddress,
  sessionCookie,
  uniqueEmail,
} from "../../helpers/accounts";
import { AdminApi, adminApi, apiSignIn, randomKeyMaterial } from "../../helpers/admin";
import { query } from "../../helpers/db";
import { settleTemporaryPassword } from "../../helpers/vaults";
import { expect, test } from "../../fixtures/test";

// @api: authorisation of every administration route, and the server's own validation and guards
// (runner stacks/e2e.md → Choosing the surface, the adversarial exception).

const SOME_ID = "0b6f2a4e-8c1d-4f3a-9e2b-7d5c6a1b2c3d";

/** Every administration route of this draft, with a body the route would accept. */
function routes(email: string): [string, string, unknown?][] {
  return [
    ["GET", "/api/v1/admin/users"],
    ["POST", "/api/v1/admin/users", { email, role: "SuperAdmin", ...randomKeyMaterial() }],
    ["PUT", `/api/v1/admin/users/${SOME_ID}`, { email, role: "SuperAdmin", status: "active" }],
    ["DELETE", `/api/v1/admin/users/${SOME_ID}`],
    ["POST", `/api/v1/admin/users/${SOME_ID}/approve`],
    ["POST", `/api/v1/admin/users/${SOME_ID}/reset-password`, randomKeyMaterial()],
    ["GET", "/api/v1/admin/settings"],
    [
      "PUT",
      "/api/v1/admin/settings",
      {
        registration: { autoApprove: true },
        limits: {
          textItemBytes: 1048576,
          fileBytes: 1048576,
          vaultBytes: 1048576,
          itemsPerVault: 1,
        },
        vault: { defaultLifetimeHours: 1, maxLifetimeHours: 1 },
        accounts: { retentionDays: 30 },
      },
    ],
  ];
}

test.describe("Administration — authorisation and guards @api", () => {
  test.beforeEach(async () => {
    await allure.epic("Scenarios");
    await allure.feature("Administration");
  });

  test("09 A standard member and a pending registration get 403 from every administration route, and nothing changes", async ({
    browser,
    newApi,
  }) => {
    const member = await newApi({ clientAddress: newClientAddress() });
    const waiting = await newApi({ clientAddress: newClientAddress() });
    const stranger = await newApi({ clientAddress: newClientAddress() });
    const admin = await adminApi(browser, await newApi());
    const smuggled = uniqueEmail("smuggled");

    const memberCookie =
      await test.step("A member registers and is approved by the SuperAdmin", async () => {
        const email = uniqueEmail("member");
        const registration = apiRegistration(email);
        const register = await member.post("/api/v1/auth/register", {
          headers: CSRF,
          data: registration.body,
        });
        expect(register.status()).toBe(201);
        const id = (await register.json()).data.account.id as string;
        expect((await admin.call("POST", `/api/v1/admin/users/${id}/approve`)).status()).toBe(200);
        const cookie = await apiSignIn(member, email, registration.authKey);
        const me = await member.get("/api/v1/auth/me", { headers: { Cookie: cookie } });
        expect((await me.json()).data.account).toMatchObject({
          role: "Standard",
          status: "active",
          permissions: ["Vault-Read", "Vault-Write"],
        });
        return cookie;
      });
    const waitingCookie = sessionCookie(
      await waiting.post("/api/v1/auth/register", {
        headers: CSRF,
        data: apiRegistration(uniqueEmail("waiting")).body,
      }),
    );

    for (const [who, client, cookie, want] of [
      ["the standard member", member, memberCookie, 403],
      ["the pending registration", waiting, waitingCookie, 403],
      ["no session", stranger, "", 401],
      [
        "a forged session",
        stranger,
        "zara_session=AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA",
        401,
      ],
    ] as const) {
      await test.step(`Every route answers ${want} to ${who}`, async () => {
        for (const [method, url, data] of routes(smuggled)) {
          const headers: Record<string, string> = { ...CSRF };
          if (cookie) headers.Cookie = cookie;
          const response = await client.fetch(url, { method, headers, data });
          expect(response.status(), `${method} ${url}`).toBe(want);
        }
      });
    }

    await test.step("Nothing was created or changed", async () => {
      expect(await query("SELECT 1 FROM users WHERE email = $1", [smuggled])).toEqual([]);
      const [row] = await query<{ value: unknown }>(
        "SELECT value FROM settings WHERE key = 'vault.maxLifetimeHours'",
      );
      expect(row.value).not.toBe(1);
    });
  });

  test("10 The administration validates its input and enforces its guards, and never answers with key material", async ({
    browser,
    newApi,
  }) => {
    const api = await newApi();
    const admin: AdminApi = await adminApi(browser, api);

    const second =
      await test.step("A second SuperAdmin is created and signs in through the API", async () => {
        const email = uniqueEmail("second-admin");
        const { user, keys } = await admin.create(email, "SuperAdmin");
        expect(user).toMatchObject({
          role: "SuperAdmin",
          status: "active",
          mustChangePassword: true,
        });
        const own = await newApi({ clientAddress: newClientAddress() });
        const cookie = await apiSignIn(own, email, keys.authKey);
        // The server holds a temporary password on the change step: replace it first.
        await settleTemporaryPassword(own, cookie, keys.authKey);
        return { user, keys, admin: new AdminApi(api, cookie) };
      });

    await test.step("Approving twice: the second answer says the account is not pending", async () => {
      const client = await newApi({ clientAddress: newClientAddress() });
      const register = await client.post("/api/v1/auth/register", {
        headers: CSRF,
        data: apiRegistration(uniqueEmail("approve-twice")).body,
      });
      const id = (await register.json()).data.account.id as string;
      const approve = await admin.call("POST", `/api/v1/admin/users/${id}/approve`);
      expect(approve.status()).toBe(200);
      expect((await approve.json()).data.user).toMatchObject({
        status: "active",
        role: "Standard",
      });
      const again = await admin.call("POST", `/api/v1/admin/users/${id}/approve`);
      expect(again.status()).toBe(409);
      expect(await again.json()).toMatchObject({ code: "NOT_PENDING" });
    });

    await test.step("Invalid bodies are refused before anything happens", async () => {
      const cases: [string, string, unknown, number, string][] = [
        [
          "POST",
          "/api/v1/admin/users",
          {
            email: uniqueEmail("p"),
            role: "Standard",
            password: "correct horse battery",
            ...randomKeyMaterial(),
          },
          400,
          "BAD_REQUEST",
        ],
        [
          "POST",
          "/api/v1/admin/users",
          { email: uniqueEmail("r"), role: "Owner", ...randomKeyMaterial() },
          400,
          "VALIDATION_ERROR",
        ],
        [
          "PUT",
          `/api/v1/admin/users/${second.user.id}`,
          { email: second.user.email, role: "SuperAdmin", status: "pending" },
          400,
          "VALIDATION_ERROR",
        ],
        [
          "PUT",
          `/api/v1/admin/users/${SOME_ID}`,
          { email: uniqueEmail("x"), role: "Standard", status: "active" },
          404,
          "NOT_FOUND",
        ],
        ["DELETE", "/api/v1/admin/users/not-an-id", undefined, 404, "NOT_FOUND"],
        [
          "POST",
          "/api/v1/admin/users",
          { email: second.user.email, role: "Standard", ...randomKeyMaterial() },
          409,
          "EMAIL_TAKEN",
        ],
      ];
      for (const [method, url, data, status, code] of cases) {
        const response = await admin.call(method as "POST", url, data);
        expect(response.status(), `${method} ${url}`).toBe(status);
        expect((await response.json()).code, `${method} ${url}`).toBe(code);
      }
    });

    await test.step("A pending registration is approved or rejected, not edited or reset", async () => {
      const client = await newApi({ clientAddress: newClientAddress() });
      const email = uniqueEmail("pending");
      const register = await client.post("/api/v1/auth/register", {
        headers: CSRF,
        data: apiRegistration(email).body,
      });
      const id = (await register.json()).data.account.id as string;
      const edit = await admin.call("PUT", `/api/v1/admin/users/${id}`, {
        email,
        role: "Standard",
        status: "active",
      });
      expect(await edit.json()).toMatchObject({ code: "ACCOUNT_PENDING" });
      const reset = await admin.call(
        "POST",
        `/api/v1/admin/users/${id}/reset-password`,
        randomKeyMaterial(),
      );
      expect(await reset.json()).toMatchObject({ code: "ACCOUNT_PENDING" });
      expect((await admin.call("DELETE", `/api/v1/admin/users/${id}`)).status()).toBe(200);
      expect((await admin.call("DELETE", `/api/v1/admin/users/${id}`)).status()).toBe(404);
    });

    await test.step("Nobody deletes, disables or resets their own account here", async () => {
      const self = second.user;
      const remove = await second.admin.call("DELETE", `/api/v1/admin/users/${self.id}`);
      expect(remove.status()).toBe(409);
      expect(await remove.json()).toMatchObject({ code: "OWN_ACCOUNT" });
      const disable = await second.admin.call("PUT", `/api/v1/admin/users/${self.id}`, {
        email: self.email,
        role: "SuperAdmin",
        status: "disabled",
      });
      expect(await disable.json()).toMatchObject({ code: "OWN_ACCOUNT" });
      const reset = await second.admin.call(
        "POST",
        `/api/v1/admin/users/${self.id}/reset-password`,
        randomKeyMaterial(),
      );
      expect(await reset.json()).toMatchObject({ code: "OWN_ACCOUNT" });
    });

    await test.step("A write without the anti-forgery header is refused", async () => {
      const response = await api.delete(`/api/v1/admin/users/${second.user.id}`, {
        headers: { Cookie: admin.cookie },
      });
      expect(response.status()).toBe(403);
      expect((await admin.user(second.user.email)).status).toBe("active");
    });

    await test.step("Answers carry no key material; the server keeps only its own hash of the auth key", async () => {
      const listing = await (await admin.call("GET", "/api/v1/admin/users?take=200")).text();
      for (const field of ["authKey", "authHash", "kdfSalt", "kdfParams", "wrappedAccountKey"]) {
        expect(listing).not.toContain(field);
      }
      expect(listing).not.toContain(second.keys.authKey);
      expect(listing).not.toContain(second.keys.wrappedAccountKey);
      const [row] = await query<{ auth_hash: string }>(
        "SELECT auth_hash FROM users WHERE id = $1",
        [second.user.id],
      );
      expect(row.auth_hash).toMatch(/^\$argon2id\$/);
      expect(row.auth_hash).not.toContain(second.keys.authKey);
    });

    await test.step("Deleting the second SuperAdmin revokes its session at once", async () => {
      expect((await admin.call("DELETE", `/api/v1/admin/users/${second.user.id}`)).status()).toBe(
        200,
      );
      expect((await second.admin.call("GET", "/api/v1/auth/me")).status()).toBe(401);
    });
  });
});
