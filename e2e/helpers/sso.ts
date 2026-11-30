import { randomBytes } from "node:crypto";
import type { APIRequestContext, APIResponse, Page } from "@playwright/test";
import type { AdminApi } from "./admin";

// Single sign-on against the dev-only OIDC simulator (apps/oidc-simulator). The browser opens the
// simulator's page on the e2e network; browserless flows (other instance, adversarial tokens) drive
// the same three hops from Node: start → the simulator's authorisation form → callback.

/** The simulator as the API and the e2e runner reach it: also the provider's issuer. */
export const SIMULATOR_URL = process.env.E2E_SIMULATOR_URL ?? "http://oidc-simulator:8080";
export const SIMULATOR_CLIENT_ID = process.env.E2E_SIMULATOR_CLIENT_ID ?? "zara-e2e";
export const SIMULATOR_CLIENT_SECRET =
  process.env.E2E_SIMULATOR_CLIENT_SECRET ?? "e2e-simulator-client-secret-7d41";
/** The simulator's public test client (PKCE only, no secret). */
export const SIMULATOR_PUBLIC_CLIENT = "zara-public";

/** The empty instance for the first single sign-on of an instance. */
export const EMPTY_URL = process.env.E2E_EMPTY_URL ?? "http://api-empty:8080";
export const EMPTY_SCHEMA = process.env.E2E_EMPTY_SCHEMA ?? "zara_sso";

/** Token behaviours the simulator offers (its "Token" select). */
export type Behaviour =
  "valid" | "wrong-nonce" | "wrong-audience" | "other-issuer" | "expired" | "bad-signature";

export interface Provider {
  id: string;
  name: string;
  issuer: string;
  clientId: string;
  clientSecretSet: boolean;
  enabled: boolean;
  accounts: number;
}

/** A placeholder identity at the simulator, unique to the calling test. */
export function simulatedIdentity(name: string) {
  const tag = randomBytes(4).toString("hex");
  return { subject: `sim-${name}-${tag}`, email: `sso.${name}.${tag}@example.test` };
}

/** A unique provider name, so parallel tests each click their own button. */
export function providerName(name: string): string {
  return `SSO ${name} ${randomBytes(3).toString("hex")}`;
}

/** Adds the simulator as a provider through the administration API. */
export async function addSimulatorProvider(
  admin: AdminApi,
  name: string,
  options: { enabled?: boolean; clientSecret?: string } = {},
): Promise<Provider> {
  const response = await admin.call("POST", "/api/v1/admin/oidc-providers", {
    name,
    issuer: SIMULATOR_URL,
    clientId: SIMULATOR_CLIENT_ID,
    clientSecret: options.clientSecret ?? SIMULATOR_CLIENT_SECRET,
    enabled: options.enabled ?? true,
  });
  if (response.status() !== 201) {
    throw new Error(`adding a provider answered ${response.status()}: ${await response.text()}`);
  }
  return (await response.json()).data.provider as Provider;
}

/** Disables a provider (a provider with accounts is never removed). */
export async function disableProvider(admin: AdminApi, provider: Provider): Promise<void> {
  await admin.call("PUT", `/api/v1/admin/oidc-providers/${provider.id}`, {
    name: provider.name,
    issuer: provider.issuer,
    clientId: provider.clientId,
    enabled: false,
  });
}

function setCookie(response: APIResponse, name: string): string | null {
  const header = response
    .headersArray()
    .find((h) => h.name.toLowerCase() === "set-cookie" && h.value.startsWith(`${name}=`));
  return header ? header.value.split(";")[0] : null;
}

export interface NodeSignOn {
  /** The start answer's redirect: the provider's authorisation URL. */
  authorizeUrl: URL;
  /** The browser-binding cookie set by the start, as a `Cookie` header value. */
  binding: string;
  /** The simulator's redirect back: the callback URL with code and state. */
  callbackUrl: URL;
}

/**
 * Hops 1 and 2 of a browserless sign-on: start on `start` (an API context of the instance), then
 * the simulator's authorisation form as a person would submit it.
 */
export async function beginNodeSignOn(
  start: APIRequestContext,
  providerId: string,
  identity: { subject: string; email: string },
  behaviour: Behaviour = "valid",
): Promise<NodeSignOn> {
  const started = await start.get(`/api/v1/auth/oidc/${providerId}/start`, { maxRedirects: 0 });
  if (started.status() !== 302) throw new Error(`start answered ${started.status()}`);
  const authorizeUrl = new URL(started.headers()["location"]);
  const binding = setCookie(started, "zara_sso");
  if (!binding) throw new Error("no binding cookie from the start");

  const form: Record<string, string> = Object.fromEntries(authorizeUrl.searchParams);
  form.preset = "";
  form.subject = identity.subject;
  form.email = identity.email;
  form.behaviour = behaviour;
  const authorized = await start.post(`${SIMULATOR_URL}/authorize`, { form, maxRedirects: 0 });
  if (authorized.status() !== 302) {
    throw new Error(`the simulator answered ${authorized.status()}: ${await authorized.text()}`);
  }
  return { authorizeUrl, binding, callbackUrl: new URL(authorized.headers()["location"]) };
}

/**
 * Hop 3: the callback, sent to `instance` (any API instance) with the binding cookie. Returns where
 * the browser would go next and the session cookie, if one was set.
 */
export async function completeNodeSignOn(
  instance: APIRequestContext,
  flow: NodeSignOn,
  alter: (url: URL) => URL = (url) => url,
): Promise<{ status: number; location: string; session: string | null }> {
  const url = alter(new URL(flow.callbackUrl));
  const response = await instance.get(`${url.pathname}${url.search}`, {
    headers: { Cookie: flow.binding },
    maxRedirects: 0,
  });
  return {
    status: response.status(),
    location: response.headers()["location"] ?? "",
    session: setCookie(response, "zara_session"),
  };
}

/** `/api/v1/auth/me` with a session cookie. */
export async function me(api: APIRequestContext, session: string) {
  const response = await api.get("/api/v1/auth/me", { headers: { Cookie: session } });
  return { status: response.status(), account: (await response.json()).data?.account };
}

/** The simulator's page, as a person uses it: types the identity, picks the token, signs in. */
export async function signInAtSimulator(
  page: Page,
  identity: { subject: string; email: string },
): Promise<void> {
  await page.getByRole("heading", { level: 1, name: "OIDC simulator" }).waitFor();
  await page.getByLabel("Subject").fill(identity.subject);
  await page.getByLabel("Email").fill(identity.email);
  await page.getByRole("button", { name: "Sign in as this identity" }).click();
}
