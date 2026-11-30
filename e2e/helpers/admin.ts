import path from "node:path";
import type { APIRequestContext, APIResponse, Browser, TestInfo } from "@playwright/test";
import { AuthPage } from "../pages/AuthPage";
import { ADMIN, CSRF, newClientAddress, sessionCookie } from "./accounts";
import { BASE_URL, RUN_DIR, slug } from "./artifacts";
import { watchContext } from "./securityWatch";
import { randomBytes } from "node:crypto";

// The administration as the e2e suite drives it: a SuperAdmin session obtained through the real
// sign-in screen, then the administration API. Scenarios whose intent is the administration
// itself use the Users and Settings pages instead (pages/UsersPage.ts, pages/SettingsPage.ts).

export type Role = "SuperAdmin" | "Standard";

export interface AdminUser {
  id: string;
  email: string;
  role: Role;
  status: "pending" | "active" | "disabled";
  authMethod: string;
  mustChangePassword: boolean;
  lastAdministrator: boolean;
}

export interface InstanceSettings {
  registration: { autoApprove: boolean };
  limits: { textItemBytes: number; fileBytes: number; vaultBytes: number; itemsPerVault: number };
  vault: { defaultLifetimeHours: number; maxLifetimeHours: number };
  accounts: { retentionDays: number };
}

/** Plan section 9.1 defaults (migration 00004); scenarios that change settings restore these. */
export const DEFAULT_SETTINGS: InstanceSettings = {
  registration: { autoApprove: false },
  limits: {
    textItemBytes: 4 * 1024 ** 2,
    fileBytes: 2 * 1024 ** 3,
    vaultBytes: 10 * 1024 ** 3,
    itemsPerVault: 100,
  },
  vault: { defaultLifetimeHours: 5, maxLifetimeHours: 168 },
  accounts: { retentionDays: 90 },
};

/** A browser context for a second actor, with its own client address and a recorded video. */
export async function newActor(browser: Browser, testInfo: TestInfo, name: string) {
  const context = await browser.newContext({
    baseURL: BASE_URL,
    locale: "en-GB",
    extraHTTPHeaders: { "X-Forwarded-For": newClientAddress() },
    recordVideo: { dir: path.join(RUN_DIR, "videos", `${slug(testInfo.title)}-${name}`) },
  });
  await watchContext(context);
  const page = await context.newPage();
  return { context, page };
}

/**
 * Signs `who` (the administrator by default) in through the sign-in screen in a throw-away browser
 * context and returns the session cookie as a `Cookie` header value. Closing the context leaves
 * the session valid on the server.
 */
export async function browserSessionCookie(
  browser: Browser,
  who: { email: string; password: string } = ADMIN,
): Promise<string> {
  const context = await browser.newContext({
    baseURL: BASE_URL,
    extraHTTPHeaders: { "X-Forwarded-For": newClientAddress() },
  });
  await watchContext(context);
  try {
    const page = await context.newPage();
    await new AuthPage(page).signIn(who.email, who.password);
    await page.getByRole("heading", { level: 1, name: "Vaults" }).waitFor({ timeout: 20_000 });
    const cookie = (await context.cookies()).find((c) => c.name === "zara_session");
    if (!cookie) throw new Error("no session cookie after signing in");
    return `zara_session=${cookie.value}`;
  } finally {
    await context.close();
  }
}

const b64url = (n: number) => randomBytes(n).toString("base64url");

/** Random key material (the server cannot tell it from real derived keys). */
export function randomKeyMaterial() {
  return {
    authKey: b64url(32),
    kdfSalt: b64url(16),
    kdfParams: { algorithm: "argon2id", memoryKiB: 65536, iterations: 3, parallelism: 1 },
    wrappedAccountKey: b64url(60),
  };
}

/** The administration API, called with one session cookie. */
export class AdminApi {
  constructor(
    private readonly api: APIRequestContext,
    readonly cookie: string,
  ) {}

  /** A raw call, for status assertions; writes carry the anti-forgery header. */
  call(method: "GET" | "POST" | "PUT" | "DELETE", url: string, data?: unknown) {
    const headers = method === "GET" ? { Cookie: this.cookie } : { Cookie: this.cookie, ...CSRF };
    return this.api.fetch(url, { method, headers, data });
  }

  private async ok<T>(response: APIResponse): Promise<T> {
    if (!response.ok()) {
      throw new Error(`${response.url()} answered ${response.status()}: ${await response.text()}`);
    }
    return (await response.json()).data as T;
  }

  /** Every account, paging through the list. */
  async users(): Promise<AdminUser[]> {
    const all: AdminUser[] = [];
    for (let skip = 0; ; skip += 200) {
      const page = await this.ok<{ items: AdminUser[]; page: { total: number } }>(
        await this.call("GET", `/api/v1/admin/users?skip=${skip}&take=200`),
      );
      all.push(...page.items);
      if (all.length >= page.page.total || page.items.length === 0) return all;
    }
  }

  async user(email: string): Promise<AdminUser> {
    const found = (await this.users()).find((u) => u.email === email);
    if (!found) throw new Error(`no account ${email}`);
    return found;
  }

  async approve(email: string): Promise<AdminUser> {
    const { id } = await this.user(email);
    return (
      await this.ok<{ user: AdminUser }>(
        await this.call("POST", `/api/v1/admin/users/${id}/approve`),
      )
    ).user;
  }

  async update(
    email: string,
    fields: { email?: string; role?: Role; status?: "active" | "disabled" },
  ): Promise<AdminUser> {
    const user = await this.user(email);
    const body = {
      email: fields.email ?? user.email,
      role: fields.role ?? user.role,
      status: fields.status ?? (user.status === "disabled" ? "disabled" : "active"),
    };
    return (
      await this.ok<{ user: AdminUser }>(
        await this.call("PUT", `/api/v1/admin/users/${user.id}`, body),
      )
    ).user;
  }

  /** Creates an account with random key material; returns it with the auth key that signs it in. */
  async create(email: string, role: Role = "Standard") {
    const keys = randomKeyMaterial();
    const { user } = await this.ok<{ user: AdminUser }>(
      await this.call("POST", "/api/v1/admin/users", { email, role, ...keys }),
    );
    return { user, keys };
  }

  async settings(): Promise<InstanceSettings> {
    return this.ok<InstanceSettings>(await this.call("GET", "/api/v1/admin/settings"));
  }

  async putSettings(settings: InstanceSettings): Promise<InstanceSettings> {
    return this.ok<InstanceSettings>(await this.call("PUT", "/api/v1/admin/settings", settings));
  }
}

/** Signs an account in through the API with its auth key; returns the session cookie. */
export async function apiSignIn(api: APIRequestContext, email: string, authKey: string) {
  const response = await api.post("/api/v1/auth/login", {
    headers: CSRF,
    data: { email, authKey },
  });
  if (response.status() !== 200) throw new Error(`login answered ${response.status()}`);
  return sessionCookie(response);
}

/** A SuperAdmin session on the main instance, through the sign-in screen, ready for the API. */
export async function adminApi(browser: Browser, api: APIRequestContext): Promise<AdminApi> {
  return new AdminApi(api, await browserSessionCookie(browser));
}
