import { randomBytes, randomUUID } from "node:crypto";
import * as allure from "allure-js-commons";
import {
  CSRF,
  apiRegistration,
  newClientAddress,
  sessionCookie,
  uniqueEmail,
} from "../../helpers/accounts";
import { adminApi } from "../../helpers/admin";
import { columnsContaining, query } from "../../helpers/db";
import {
  EMPTY_SCHEMA,
  EMPTY_URL,
  SIMULATOR_PUBLIC_CLIENT,
  SIMULATOR_URL,
  addSimulatorProvider,
  beginNodeSignOn,
  completeNodeSignOn,
  disableProvider,
  me,
  providerName,
  simulatedIdentity,
  type Behaviour,
} from "../../helpers/sso";
import { expect, test } from "../../fixtures/test";

// @api: what no screen can express — tokens the simulator breaks on purpose, a replayed or altered
// state, a callback landing on another instance, an empty instance, what responses and the database
// hold (runner stacks/e2e.md → Choosing the surface, the adversarial exception).

const PEER_URL = process.env.E2E_PEER_URL ?? "http://api-peer:8080";
const REFUSED = "/signin?sso=failed";

test.describe("Single sign-on — identity, tokens and instances @api", () => {
  test.beforeEach(async () => {
    await allure.epic("Scenarios");
    await allure.feature("Single sign-on");
  });

  test("04 An SSO identity whose email equals an existing password account does not get that account", async ({
    browser,
    api,
    newApi,
  }) => {
    const admin = await adminApi(browser, api);
    const provider = await addSimulatorProvider(admin, providerName("email"));
    const email = uniqueEmail("shared");
    try {
      const password = await test.step("A password account exists with this email", async () => {
        const registration = apiRegistration(email);
        const response = await api.post("/api/v1/auth/register", {
          headers: CSRF,
          data: registration.body,
        });
        expect(response.status()).toBe(201);
        return { ...registration, id: (await response.json()).data.account.id as string };
      });

      await test.step("The SSO identity with the same email gets an account of its own", async () => {
        const flow = await beginNodeSignOn(api, provider.id, {
          subject: `sim-shared-${randomBytes(4).toString("hex")}`,
          email,
        });
        const done = await completeNodeSignOn(await newApi(), flow);
        expect(done.location).toBe("/");
        const account = (await me(await newApi(), done.session ?? "")).account;
        expect(account.id).not.toBe(password.id);
        expect(account).toMatchObject({ authMethod: "oidc", status: "pending", email });
      });

      await test.step("The password account is untouched and still signs in with its key", async () => {
        const login = await (
          await newApi()
        ).post("/api/v1/auth/login", {
          headers: CSRF,
          data: { email, authKey: password.authKey },
        });
        expect(login.status()).toBe(200);
        const account = (await me(await newApi(), sessionCookie(login))).account;
        expect(account).toMatchObject({ id: password.id, authMethod: "password" });
      });
    } finally {
      await disableProvider(admin, provider);
    }
  });

  test("05 A replayed or altered state, a wrong nonce, a token from another issuer or audience, an expired or forged token are all refused", async ({
    browser,
    api,
    newApi,
  }) => {
    const admin = await adminApi(browser, api);
    const provider = await addSimulatorProvider(admin, providerName("adversarial"));
    try {
      const behaviours: Behaviour[] = [
        "wrong-nonce",
        "other-issuer",
        "wrong-audience",
        "expired",
        "bad-signature",
      ];
      for (const behaviour of behaviours) {
        await test.step(`A token with ${behaviour} is refused and no account is created`, async () => {
          const identity = simulatedIdentity(behaviour);
          const flow = await beginNodeSignOn(api, provider.id, identity, behaviour);
          const done = await completeNodeSignOn(await newApi(), flow);
          expect(done).toMatchObject({ status: 302, location: REFUSED, session: null });
          const rows = await query("SELECT 1 FROM users WHERE oidc_subject = $1", [
            identity.subject,
          ]);
          expect(rows).toHaveLength(0);
        });
      }

      await test.step("An altered state is refused", async () => {
        const flow = await beginNodeSignOn(api, provider.id, simulatedIdentity("altered"));
        const done = await completeNodeSignOn(await newApi(), flow, (url) => {
          url.searchParams.set("state", `${url.searchParams.get("state")}x`);
          return url;
        });
        expect(done).toMatchObject({ location: REFUSED, session: null });
      });

      await test.step("A callback without the starting browser's cookie is refused", async () => {
        const flow = await beginNodeSignOn(api, provider.id, simulatedIdentity("unbound"));
        const done = await completeNodeSignOn(await newApi(), {
          ...flow,
          binding: "zara_sso=forged",
        });
        expect(done).toMatchObject({ location: REFUSED, session: null });
      });

      await test.step("A replayed state is refused after one successful use", async () => {
        const flow = await beginNodeSignOn(api, provider.id, simulatedIdentity("replayed"));
        const first = await completeNodeSignOn(await newApi(), flow);
        expect(first.location).toBe("/");
        expect(first.session).not.toBeNull();
        const replay = await completeNodeSignOn(await newApi(), flow);
        expect(replay).toMatchObject({ location: REFUSED, session: null });
      });

      await test.step("The handshake left nothing readable: state, nonce and binding are hashes", async () => {
        const flow = await beginNodeSignOn(api, provider.id, simulatedIdentity("stored"));
        const state = flow.callbackUrl.searchParams.get("state") ?? "";
        const nonce = flow.authorizeUrl.searchParams.get("nonce") ?? "";
        const binding = flow.binding.split("=")[1];
        expect(
          await columnsContaining({
            text: [state, nonce, binding],
            bytes: [Buffer.from(state), Buffer.from(nonce), Buffer.from(binding)],
          }),
        ).toEqual([]);
      });
    } finally {
      await disableProvider(admin, provider);
    }
  });

  test("06 The client secret never appears in a response and is stored encrypted", async ({
    browser,
    api,
  }) => {
    const admin = await adminApi(browser, api);
    const secret = `secret-${randomBytes(12).toString("hex")}`;
    const name = providerName("secret");
    const bodies: string[] = [];

    await test.step("Add a provider with a secret: the answer only says one is set", async () => {
      const response = await admin.call("POST", "/api/v1/admin/oidc-providers", {
        name,
        issuer: "https://id.example.com",
        clientId: "zara-web",
        clientSecret: secret,
        enabled: false,
      });
      expect(response.status()).toBe(201);
      const text = await response.text();
      bodies.push(text);
      expect(JSON.parse(text).data.provider).toMatchObject({ name, clientSecretSet: true });
    });

    const provider = (
      (await (await admin.call("GET", "/api/v1/admin/oidc-providers")).json()).data.providers as {
        id: string;
        name: string;
      }[]
    ).find((p) => p.name === name);
    if (!provider) throw new Error("provider not listed");

    await test.step("List, edit without the secret, enable, and read the public config", async () => {
      bodies.push(await (await admin.call("GET", "/api/v1/admin/oidc-providers")).text());
      const edit = await admin.call("PUT", `/api/v1/admin/oidc-providers/${provider.id}`, {
        name,
        issuer: "https://id.example.com",
        clientId: "zara-web",
        enabled: true,
      });
      expect(edit.status()).toBe(200);
      const text = await edit.text();
      bodies.push(text);
      expect(JSON.parse(text).data.provider.clientSecretSet).toBe(true);
      const config = await api.get("/api/v1/config");
      const configText = await config.text();
      bodies.push(configText);
      expect(JSON.parse(configText).data.ssoProviders).toContainEqual({ id: provider.id, name });
      expect(JSON.parse(configText).data.ssoProviders[0]).not.toHaveProperty("issuer");
      for (const body of bodies) expect(body).not.toContain(secret);
    });

    await test.step("The database holds only its ciphertext", async () => {
      expect(await columnsContaining({ text: [secret], bytes: [Buffer.from(secret)] })).toEqual([]);
      const [row] = await query<{ enc_client_secret: Buffer }>(
        "SELECT enc_client_secret FROM oidc_providers WHERE id = $1",
        [provider.id],
      );
      expect(row.enc_client_secret.length).toBe(12 + secret.length + 16);
    });

    await test.step("A provider without accounts can be removed", async () => {
      expect(
        (await admin.call("DELETE", `/api/v1/admin/oidc-providers/${provider.id}`)).status(),
      ).toBe(200);
    });
  });

  test("07 The callback completes when it lands on a different instance than the start", async ({
    browser,
    api,
    newApi,
  }) => {
    const admin = await adminApi(browser, api);
    const provider = await addSimulatorProvider(admin, providerName("peer"));
    const identity = simulatedIdentity("peer");
    try {
      const flow = await test.step("Start on the main instance", () =>
        beginNodeSignOn(api, provider.id, identity));
      const done =
        await test.step("The provider sends the browser back to the other instance", async () =>
          completeNodeSignOn(await newApi({ baseURL: PEER_URL }), flow));
      expect(done.location).toBe("/");
      expect(done.session).not.toBeNull();
      await test.step("The session works on the main instance", async () => {
        const account = (await me(api, done.session ?? "")).account;
        expect(account).toMatchObject({ authMethod: "oidc", email: identity.email });
        const [row] = await query<{ last_sign_in_at: Date | null }>(
          "SELECT last_sign_in_at FROM users WHERE id = $1",
          [account.id],
        );
        expect(row.last_sign_in_at).not.toBeNull();
      });
    } finally {
      await disableProvider(admin, provider);
    }
  });

  test("08 On an empty instance the first SSO sign-in becomes SuperAdmin; the next one waits", async ({
    newApi,
  }) => {
    const empty = await newApi({ baseURL: EMPTY_URL, clientAddress: newClientAddress() });
    const providerId = randomUUID();

    await test.step("The empty instance has no account and one public provider", async () => {
      // An empty instance has no administrator to add a provider: the row is written as an
      // operator would restore it (a public client: no secret to seal).
      await query(
        `INSERT INTO oidc_providers (id, name, issuer, client_id, enabled, created_by, updated_by)
         VALUES ($1, 'First SSO', $2, $3, true, 'e2e', 'e2e')`,
        [providerId, SIMULATOR_URL, SIMULATOR_PUBLIC_CLIENT],
        EMPTY_SCHEMA,
      );
      const config = (await (await empty.get("/api/v1/config")).json()).data;
      expect(config.hasAccounts).toBe(false);
      expect(config.ssoProviders).toEqual([{ id: providerId, name: "First SSO" }]);
    });

    await test.step("The first identity becomes an active SuperAdmin", async () => {
      const flow = await beginNodeSignOn(empty, providerId, simulatedIdentity("first-admin"));
      const done = await completeNodeSignOn(await newApi({ baseURL: EMPTY_URL }), flow);
      expect(done.location).toBe("/");
      const account = (await me(empty, done.session ?? "")).account;
      expect(account).toMatchObject({
        role: "SuperAdmin",
        status: "active",
        authMethod: "oidc",
        permissions: ["Global-ReadWrite"],
      });
    });

    await test.step("A second identity waits for approval", async () => {
      const flow = await beginNodeSignOn(empty, providerId, simulatedIdentity("second"));
      const done = await completeNodeSignOn(await newApi({ baseURL: EMPTY_URL }), flow);
      const account = (await me(empty, done.session ?? "")).account;
      expect(account).toMatchObject({ role: "Standard", status: "pending" });
    });
  });
});
