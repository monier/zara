import { randomBytes, randomUUID } from "node:crypto";
import { expect, type APIRequestContext, type Browser, type Page } from "@playwright/test";
import { AuthPage } from "../pages/AuthPage";
import { OwnerPage } from "../pages/OwnerPage";
import { CSRF, PASSWORD, apiRegistration, newClientAddress, uniqueEmail } from "./accounts";
import { AdminApi, adminApi, apiSignIn, randomKeyMaterial } from "./admin";

// Vault set-ups for the Vaults slice. Browser owners register through the real screens (their
// keys are real, so vaults open); API-only owners use random key material, which the server
// cannot tell from real derived keys — enough for authorisation, limits and live-update checks.

const b64url = (n: number) => randomBytes(n).toString("base64url");

/** A vault body with random share material and ciphertext (a server-side-only vault). */
export function randomVaultBody(extra: Record<string, unknown> = {}) {
  return {
    tag: b64url(16),
    encVaultId: b64url(36),
    encName: b64url(44),
    wrappedVkOwner: b64url(60),
    shareSalt: b64url(16),
    verifier: b64url(32),
    wrappedVkShare: b64url(60),
    encPassword: b64url(34),
    ...extra,
  };
}

/** A random item ciphertext of `size` bytes. */
export function randomPayload(size = 64): string {
  return b64url(size);
}

/** API calls with one session cookie; writes carry the anti-forgery header. */
export class OwnerApi {
  constructor(
    readonly api: APIRequestContext,
    readonly cookie: string,
  ) {}

  call(method: "GET" | "POST" | "PUT" | "DELETE", url: string, data?: unknown) {
    const headers = method === "GET" ? { Cookie: this.cookie } : { Cookie: this.cookie, ...CSRF };
    return this.api.fetch(url, { method, headers, data });
  }

  /** Creates a server-side-only vault and returns its detail. */
  async createVault(extra: Record<string, unknown> = {}) {
    const response = await this.call("POST", "/api/v1/vaults", randomVaultBody(extra));
    expect(response.status(), await response.text()).toBe(201);
    return (await response.json()).data.vault as {
      id: string;
      seq: number;
      createdAt: string;
      expiresAt: string;
      maxExpiresAt: string;
      encName: string;
    };
  }

  /** Adds a text item and returns its id, revision and the vault's seq. */
  async addItem(vaultId: string, size = 64) {
    const id = randomUUID();
    const response = await this.call("POST", `/api/v1/vaults/${vaultId}/items`, {
      id,
      type: "text",
      encPayload: randomPayload(size),
    });
    expect(response.status(), await response.text()).toBe(201);
    const data = (await response.json()).data as { item: { id: string; rev: number }; seq: number };
    return { id, rev: data.item.rev, seq: data.seq };
  }
}

/**
 * An active Standard account usable through the API: registered with random key material,
 * approved by the SuperAdmin, signed in. (An account created by the SuperAdmin would first have
 * to replace its temporary password.)
 */
export async function apiOwner(
  browser: Browser,
  newApi: (o?: { clientAddress?: string; baseURL?: string }) => Promise<APIRequestContext>,
  admin?: AdminApi,
): Promise<OwnerApi & { email: string }> {
  const api = await newApi({ clientAddress: newClientAddress() });
  const email = uniqueEmail("vault-owner");
  const registration = apiRegistration(email);
  const register = await api.post("/api/v1/auth/register", {
    headers: CSRF,
    data: registration.body,
  });
  expect(register.status()).toBe(201);
  await (admin ?? (await adminApi(browser, await newApi()))).approve(email);
  const cookie = await apiSignIn(api, email, registration.authKey);
  return Object.assign(new OwnerApi(api, cookie), { email });
}

/**
 * Replaces an account's temporary password through PUT /auth/keys (new random key material), as
 * the forced password-change step does — the server refuses everything else until then.
 */
export async function settleTemporaryPassword(
  api: APIRequestContext,
  cookie: string,
  currentAuthKey: string,
): Promise<void> {
  const response = await api.put("/api/v1/auth/keys", {
    headers: { Cookie: cookie, ...CSRF },
    data: { currentAuthKey, ...randomKeyMaterial() },
  });
  expect(response.status(), await response.text()).toBe(200);
}

/**
 * Registers an owner through the screens in `page` (real keys in this browser), has the SuperAdmin
 * approve it, and lands on the vault list.
 */
export async function browserOwner(
  page: Page,
  browser: Browser,
  newApi: () => Promise<APIRequestContext>,
): Promise<string> {
  const email = uniqueEmail("owner");
  await new AuthPage(page).register(email, PASSWORD);
  const owner = new OwnerPage(page);
  await expect(owner.pendingHeading).toBeVisible({ timeout: 20_000 });
  await (await adminApi(browser, await newApi())).approve(email);
  await page.reload();
  await expect(owner.vaultsHeading).toBeVisible({ timeout: 15_000 });
  return email;
}
