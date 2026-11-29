import type { Locator, Page } from "@playwright/test";

/** The Settings page (administration): the Registration, Limits and Retention cards. */
export class SettingsPage {
  readonly heading: Locator;
  readonly cards: Locator;
  readonly autoApprove: Locator;
  readonly textItem: Locator;
  readonly file: Locator;
  readonly vault: Locator;
  readonly items: Locator;
  readonly accountRetention: Locator;
  readonly save: Locator;
  readonly saved: Locator;
  readonly error: Locator;

  constructor(private readonly page: Page) {
    this.heading = page.getByRole("heading", { level: 1, name: "Settings" });
    this.cards = page.getByRole("main").getByRole("region");
    this.autoApprove = page.getByRole("switch", {
      name: /Approve new registrations automatically/,
    });
    this.textItem = page.getByLabel("Text item");
    this.file = page.getByLabel("File", { exact: true });
    this.vault = page.getByLabel("Vault, total");
    this.items = page.getByLabel("Items per vault");
    this.accountRetention = page.getByLabel(/Delete accounts not signed in for/);
    this.save = page.getByRole("button", { name: "Save settings" });
    this.saved = page.getByText("Saved.");
    this.error = page.getByRole("alert");
  }

  async open(): Promise<void> {
    await this.page.goto("/settings");
    await this.heading.waitFor();
    await this.save.and(this.page.locator(":enabled")).waitFor();
  }
}
