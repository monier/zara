// Administration flows that need the browser's cryptography (plan section 3.1, assumption A-4):
// a temporary password is generated here, the account's key material is derived from it here, and
// only that material is sent. The password is handed back to be shown once; it is kept nowhere.

import { newAccountKeys } from "./account";
import * as api from "./api/admin";
import { generateTemporaryPassword } from "./crypto";

/** Fired after a change to the accounts, so the header's pending count refreshes. */
export const USERS_CHANGED_EVENT = "zara:users-changed";

export function announceUsersChanged(): void {
  window.dispatchEvent(new Event(USERS_CHANGED_EVENT));
}

export interface TemporaryCredentials {
  user: api.AdminUser;
  temporaryPassword: string;
}

/** Creates an active account that must change its temporary password at first sign-in. */
export async function createUserWithTemporaryPassword(
  email: string,
  role: api.Role,
): Promise<TemporaryCredentials> {
  const temporaryPassword = generateTemporaryPassword();
  const { keys } = await newAccountKeys(temporaryPassword);
  const { user } = await api.createUser(email, role, keys);
  return { user, temporaryPassword };
}

/**
 * Gives an account a new temporary password. Its old account key cannot be re-wrapped (its
 * password is unknown here), so a new one is created and the server deletes the account's vaults.
 */
export async function resetUserPassword(id: string): Promise<TemporaryCredentials> {
  const temporaryPassword = generateTemporaryPassword();
  const { keys } = await newAccountKeys(temporaryPassword);
  const { user } = await api.resetPassword(id, keys);
  return { user, temporaryPassword };
}
