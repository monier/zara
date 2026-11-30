import type { Locator, Page } from "@playwright/test";

export interface StoredKey {
  present: boolean;
  extractable?: boolean;
  usages?: string[];
}

/** The signed-in screens: the header, the vault list, "Waiting for approval", the password change. */
export class OwnerPage {
  readonly vaultsHeading: Locator;
  readonly emptyVaults: Locator;
  readonly accountEmail: Locator;
  readonly signOut: Locator;
  readonly pendingHeading: Locator;
  readonly pendingText: Locator;
  readonly backToSignIn: Locator;
  readonly changePasswordHeading: Locator;
  readonly currentPassword: Locator;
  readonly newPassword: Locator;
  readonly repeatNewPassword: Locator;
  readonly changePassword: Locator;

  constructor(private readonly page: Page) {
    this.vaultsHeading = page.getByRole("heading", { level: 1, name: "Vaults" });
    this.emptyVaults = page.getByText("No vaults yet.");
    this.accountEmail = page.getByTestId("account-email");
    this.signOut = page.getByRole("button", { name: "Sign out" });
    this.pendingHeading = page.getByRole("heading", { level: 1, name: "Waiting for approval" });
    this.pendingText = page.getByText(/Your registration for .* was received/);
    this.backToSignIn = page.getByRole("button", { name: "Back to sign in" });
    this.changePasswordHeading = page.getByRole("heading", { name: "Choose a new password" });
    this.currentPassword = page.getByLabel("Current password");
    this.newPassword = page.getByLabel("New password", { exact: true });
    this.repeatNewPassword = page.getByLabel("Repeat new password");
    this.changePassword = page.getByRole("button", { name: "Change password" });
  }

  /**
   * Signs out and waits for the sign-in screen. The app shows it only once `POST /auth/logout` has
   * answered, so a navigation made right after cannot abort the logout and leave the session
   * alive (the next load would then open the vault list instead of the sign-in screen).
   */
  async signOutAndWait(): Promise<void> {
    await this.signOut.click();
    await this.page.getByRole("button", { name: "Sign in", exact: true }).waitFor();
  }

  async goto(path: string): Promise<void> {
    await this.page.goto(path);
    await this.page.waitForLoadState("networkidle");
  }

  /** Calls the API from inside the page, with the browser's own session cookie. */
  async fetchJson(path: string): Promise<{ status: number; body: Record<string, unknown> }> {
    return this.page.evaluate(async (target) => {
      const response = await fetch(target, { credentials: "same-origin" });
      return { status: response.status, body: (await response.json()) as Record<string, unknown> };
    }, path);
  }

  /** The account key in this browser's key store (IndexedDB `zara-keys`), without its bytes. */
  async storedAccountKey(): Promise<StoredKey> {
    return this.page.evaluate(
      () =>
        new Promise<StoredKey>((resolve, reject) => {
          const open = indexedDB.open("zara-keys", 1);
          open.onupgradeneeded = () => open.result.createObjectStore("keys");
          open.onerror = () => reject(open.error);
          open.onsuccess = () => {
            const db = open.result;
            const get = db.transaction("keys", "readonly").objectStore("keys").get("account");
            get.onerror = () => reject(get.error);
            get.onsuccess = () => {
              const key = get.result as CryptoKey | undefined;
              db.close();
              resolve(
                key
                  ? { present: true, extractable: key.extractable, usages: [...key.usages].sort() }
                  : { present: false },
              );
            };
          };
        }),
    );
  }
}
