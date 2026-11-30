// @vitest-environment node
import "fake-indexeddb/auto";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import {
  WrongPassphraseError,
  needsPassphrase,
  setPassphrase,
  unlockWithPassphrase,
} from "./account";
import type { Account } from "./api/auth";
import { ACCOUNT_KEY_ID, keyStore } from "./crypto";

const PASSPHRASE = "correct horse battery";

function ssoAccount(overrides: Partial<Account> = {}): Account {
  return {
    id: "u1",
    email: "sso.user@example.test",
    role: "Standard",
    status: "active",
    authMethod: "oidc",
    mustChangePassword: false,
    permissions: ["Vault-Read", "Vault-Write"],
    kdfSalt: "",
    kdfParams: { algorithm: "argon2id", memoryKiB: 65536, iterations: 3, parallelism: 1 },
    wrappedAccountKey: "",
    ...overrides,
  };
}

let sent: { url: string; body: string }[] = [];

beforeEach(async () => {
  sent = [];
  await keyStore.clear();
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string, init: RequestInit) => {
      const body = String(init.body ?? "");
      sent.push({ url, body });
      const keys = JSON.parse(body) as Record<string, unknown>;
      return new Response(
        JSON.stringify({ status: "Success", message: "OK", data: { account: ssoAccount(keys) } }),
        { status: 200 },
      );
    }),
  );
});

afterEach(() => vi.unstubAllGlobals());

describe("single sign-on passphrase", () => {
  it("sets the first passphrase: new key material, no current key, the passphrase never sent", async () => {
    expect(needsPassphrase(ssoAccount())).toBe(true);
    const account = await setPassphrase(PASSPHRASE);

    expect(sent).toHaveLength(1);
    expect(sent[0].url).toBe("/api/v1/auth/keys");
    const body = JSON.parse(sent[0].body) as Record<string, unknown>;
    expect(Object.keys(body).sort()).toEqual([
      "authKey",
      "kdfParams",
      "kdfSalt",
      "wrappedAccountKey",
    ]);
    expect(sent[0].body).not.toContain(PASSPHRASE);
    expect(await keyStore.get(ACCOUNT_KEY_ID)).toBeDefined();

    // Another browser: unlocked locally with the same passphrase, without any request.
    await keyStore.clear();
    sent = [];
    await unlockWithPassphrase(account, PASSPHRASE);
    expect(sent).toHaveLength(0);
    const key = await keyStore.get(ACCOUNT_KEY_ID);
    expect(key?.extractable).toBe(false);
  });

  it("detects a wrong passphrase locally and stores nothing", async () => {
    const account = await setPassphrase(PASSPHRASE);
    await keyStore.clear();
    sent = [];
    await expect(unlockWithPassphrase(account, "a wrong passphrase")).rejects.toBeInstanceOf(
      WrongPassphraseError,
    );
    expect(sent).toHaveLength(0);
    expect(await keyStore.get(ACCOUNT_KEY_ID)).toBeUndefined();
  });
});
