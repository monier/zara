// Account flows: the browser derives every key (plan section 3.1); the server receives only the
// auth key, the KDF salt and parameters, and the wrapped account key — never the password.

import * as api from "./api/auth";
import {
  ACCOUNT_KEY_ID,
  DEFAULT_KDF_PARAMS,
  assertKdfParams,
  createAccountKey,
  deriveAccountKeys,
  fromBase64Url,
  generateSalt,
  keyStore,
  openAccountKey,
  rewrapAccountKey,
  toBase64Url,
} from "./crypto";

/** Shortest password accepted for a new account, a new password or a new SSO passphrase. */
export const MIN_PASSWORD_LENGTH = 8;

/**
 * The key material of a new account protected by `password`: a fresh salt, the derived auth key,
 * and a new random account key wrapped under the password's key. Only this material is sent; the
 * password and the unwrapped account key stay in this browser.
 */
export async function newAccountKeys(
  password: string,
): Promise<{ keys: api.KeyMaterial; accountKey: CryptoKey }> {
  const kdfParams = { ...DEFAULT_KDF_PARAMS };
  const kdfSalt = generateSalt();
  const { authKey, kek } = await deriveAccountKeys(password, kdfSalt, kdfParams);
  const { accountKey, wrappedAccountKey } = await createAccountKey(kek);
  return {
    accountKey,
    keys: {
      authKey: toBase64Url(authKey),
      kdfSalt: toBase64Url(kdfSalt),
      kdfParams,
      wrappedAccountKey: toBase64Url(wrappedAccountKey),
    },
  };
}

/** Registers an account and keeps its new account key in this browser. */
export async function registerAccount(email: string, password: string): Promise<api.Account> {
  const { keys, accountKey } = await newAccountKeys(password);
  const { account } = await api.register(email, keys);
  await keyStore.put(ACCOUNT_KEY_ID, accountKey);
  return account;
}

/** Signs in and keeps the account key, unwrapped as a non-extractable key, in this browser. */
export async function signIn(email: string, password: string): Promise<api.Account> {
  const salt = await api.prelogin(email);
  assertKdfParams(salt.kdfParams);
  const { authKey, kek } = await deriveAccountKeys(
    password,
    fromBase64Url(salt.kdfSalt),
    salt.kdfParams,
  );
  const { account } = await api.login(email, toBase64Url(authKey));
  const accountKey = await openAccountKey(kek, fromBase64Url(account.wrappedAccountKey));
  await keyStore.put(ACCOUNT_KEY_ID, accountKey);
  return account;
}

/** Changes the password: the same account key, re-wrapped under the new password's key. */
export async function changePassword(
  account: api.Account,
  currentPassword: string,
  newPassword: string,
): Promise<api.Account> {
  assertKdfParams(account.kdfParams);
  const current = await deriveAccountKeys(
    currentPassword,
    fromBase64Url(account.kdfSalt),
    account.kdfParams,
  );
  const kdfParams = { ...DEFAULT_KDF_PARAMS };
  const kdfSalt = generateSalt();
  const next = await deriveAccountKeys(newPassword, kdfSalt, kdfParams);
  const wrappedAccountKey = await rewrapAccountKey(
    current.kek,
    next.kek,
    fromBase64Url(account.wrappedAccountKey),
  );
  const result = await api.setKeys(toBase64Url(current.authKey), {
    authKey: toBase64Url(next.authKey),
    kdfSalt: toBase64Url(kdfSalt),
    kdfParams,
    wrappedAccountKey: toBase64Url(wrappedAccountKey),
  });
  return result.account;
}

/** True for a single sign-on account (its key is unlocked with a separate passphrase). */
export const isSsoAccount = (account: api.Account) => account.authMethod === "oidc";

/** True when the account has no key material yet (a single sign-on account before its passphrase). */
export const needsPassphrase = (account: api.Account) => account.wrappedAccountKey === "";

/**
 * A single sign-on account's first encryption passphrase (assumption A-5): the browser creates the
 * account key and sends it wrapped under the passphrase's key, with the derived auth key — exactly
 * a password registration's material. The passphrase never leaves this browser.
 */
export async function setPassphrase(passphrase: string): Promise<api.Account> {
  const { keys, accountKey } = await newAccountKeys(passphrase);
  const { account } = await api.setKeys(undefined, keys);
  await keyStore.put(ACCOUNT_KEY_ID, accountKey);
  return account;
}

/** The account key could not be opened with this passphrase (detected here; nothing was sent). */
export class WrongPassphraseError extends Error {
  constructor() {
    super("wrong passphrase");
    this.name = "WrongPassphraseError";
  }
}

/**
 * Unlocks a single sign-on account on this browser: derives the key from the passphrase and opens
 * the wrapped account key locally. A wrong passphrase fails to unwrap — no request is made.
 */
export async function unlockWithPassphrase(
  account: api.Account,
  passphrase: string,
): Promise<void> {
  assertKdfParams(account.kdfParams);
  const { kek } = await deriveAccountKeys(
    passphrase,
    fromBase64Url(account.kdfSalt),
    account.kdfParams,
  );
  let accountKey: CryptoKey;
  try {
    accountKey = await openAccountKey(kek, fromBase64Url(account.wrappedAccountKey));
  } catch {
    throw new WrongPassphraseError();
  }
  await keyStore.put(ACCOUNT_KEY_ID, accountKey);
}

/** Ends the session and removes every key this browser holds. */
export async function signOut(): Promise<void> {
  try {
    await api.logout();
  } finally {
    await keyStore.clear();
  }
}

export type RestoredSession =
  | { kind: "signedOut" }
  | { kind: "signedIn"; account: api.Account; locked: boolean }
  | { kind: "locked" };

/**
 * Restores the session after a reload or a browser restart: the server confirms it (fresh
 * permissions), and the account key must still be in this browser.
 */
export async function restoreSession(): Promise<RestoredSession> {
  let account: api.Account;
  try {
    ({ account } = await api.me());
  } catch (error) {
    if (error instanceof Error && "status" in error && error.status === 401) {
      await keyStore.clear();
      return { kind: "signedOut" };
    }
    throw error;
  }
  const key = await keyStore.get(ACCOUNT_KEY_ID);
  if (!key && isSsoAccount(account)) {
    // Single sign-on on a new browser (or before the first passphrase): the session stays, the
    // passphrase screen unlocks it.
    return { kind: "signedIn", account, locked: true };
  }
  if (!key) {
    // A valid session but no key here (storage cleared): sign in again to unlock.
    await signOut();
    return { kind: "locked" };
  }
  return { kind: "signedIn", account, locked: false };
}

/** Forgets every key after the server reported the session ended. */
export async function forgetKeys(): Promise<void> {
  await keyStore.clear();
}
