import { randomBytes, randomInt } from "node:crypto";
import type { APIResponse } from "@playwright/test";

/** The administrator created by scenario 01 on the main instance (placeholder identity). */
export const ADMIN = { email: "admin@example.test", password: "correct horse battery staple" };

/** A password every e2e account uses unless a scenario needs another. */
export const PASSWORD = "correct horse battery";

/** Header the API requires on every write. */
export const CSRF = { "X-Zara-Csrf": "1" } as const;

/** A random client address, so per-address limits never couple independent tests. */
export function newClientAddress(): string {
  return `10.${randomInt(256)}.${randomInt(256)}.${randomInt(1, 255)}`;
}

/** A unique placeholder email. */
export function uniqueEmail(name: string): string {
  return `${name}.${randomBytes(4).toString("hex")}@example.test`;
}

const b64url = (n: number) => randomBytes(n).toString("base64url");

/**
 * A registration body with random key material, for scenarios that only exercise the server
 * (limits, races, authorisation): the server cannot tell real derived keys from random bytes.
 * Such an account cannot be opened in the browser — register through the UI for that.
 */
export function apiRegistration(email: string) {
  const authKey = b64url(32);
  return {
    authKey,
    body: {
      email,
      authKey,
      kdfSalt: b64url(16),
      kdfParams: { algorithm: "argon2id", memoryKiB: 65536, iterations: 3, parallelism: 1 },
      wrappedAccountKey: b64url(60),
    },
  };
}

/** The session cookie set by a response, as a `Cookie` header value. */
export function sessionCookie(response: APIResponse): string {
  const header = response
    .headersArray()
    .find((h) => h.name.toLowerCase() === "set-cookie" && h.value.startsWith("zara_session="));
  if (!header) throw new Error("no session cookie in the response");
  return header.value.split(";")[0];
}
