import type { Locator, Page } from "@playwright/test";

/** The Users page (administration) and the header links that lead to it. */
export class UsersPage {
  readonly heading: Locator;
  readonly usersLink: Locator;
  readonly settingsLink: Locator;
  readonly pendingCount: Locator;
  readonly newEmail: Locator;
  readonly newRole: Locator;
  readonly add: Locator;
  readonly temporaryPassword: Locator;
  readonly temporaryBanner: Locator;
  readonly done: Locator;
  readonly dialog: Locator;
  readonly error: Locator;

  constructor(private readonly page: Page) {
    this.heading = page.getByRole("heading", { level: 1, name: "Users" });
    const nav = page.getByRole("navigation", { name: "Main" });
    this.usersLink = nav.getByRole("link", { name: /^Users/ });
    this.settingsLink = nav.getByRole("link", { name: "Settings" });
    this.pendingCount = page.getByTestId("pending-count");
    this.newEmail = page.getByLabel("Email of the new user");
    this.newRole = page.getByLabel("Role of the new user");
    this.add = page.getByRole("button", { name: "Add user" });
    this.temporaryPassword = page.getByTestId("temporary-password");
    this.temporaryBanner = page.getByRole("status").filter({ hasText: "Temporary password for" });
    this.done = page.getByRole("button", { name: "Done" });
    this.dialog = page.getByRole("dialog");
    this.error = page.getByRole("alert");
  }

  async open(): Promise<void> {
    await this.page.goto("/users");
    await this.heading.waitFor();
    await this.page.getByTestId("user-row").first().waitFor();
  }

  row(email: string): Locator {
    return this.page.locator(`[data-testid="user-row"][data-email="${email}"]`);
  }

  status(email: string): Locator {
    return this.row(email).locator("td").nth(2);
  }

  role(email: string): Locator {
    return this.page.getByLabel(`Role of ${email}`);
  }

  action(
    name: "Approve" | "Reject" | "Reset password" | "Disable" | "Enable" | "Delete",
    email: string,
  ) {
    return this.page.getByRole("button", { name: `${name} ${email}`, exact: true });
  }

  notice(text: string | RegExp): Locator {
    return this.page.getByRole("status").filter({ hasText: text });
  }

  /** Adds a user through the form; the browser derives the keys (about a second). */
  async addUser(email: string, role: "Standard" | "SuperAdmin" = "Standard"): Promise<string> {
    await this.newEmail.fill(email);
    await this.newRole.selectOption(role);
    await this.add.click();
    await this.temporaryPassword.waitFor({ timeout: 20_000 });
    return (await this.temporaryPassword.textContent()) ?? "";
  }

  /** Confirms the open dialog with its action button. */
  async confirm(action: string): Promise<void> {
    await this.dialog.getByRole("button", { name: action, exact: true }).click();
  }
}
