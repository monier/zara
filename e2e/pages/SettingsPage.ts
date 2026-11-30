import type { Locator, Page } from "@playwright/test";

/** The Settings page (administration): Registration, Limits, Retention and Single sign-on cards. */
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
  readonly sso: Locator;
  readonly ssoName: Locator;
  readonly ssoIssuer: Locator;
  readonly ssoClientId: Locator;
  readonly ssoClientSecret: Locator;
  readonly ssoAdd: Locator;
  readonly ssoRedirectUri: Locator;
  readonly ssoStatus: Locator;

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
    // The settings form's error line (the Single sign-on card has its own).
    this.error = page.getByRole("main").locator("form").first().getByRole("alert");
    this.sso = page.getByRole("region", { name: "Single sign-on (OIDC)" });
    this.ssoName = page.getByLabel("Name on the button");
    this.ssoIssuer = page.getByLabel("Issuer URL");
    this.ssoClientId = page.getByLabel("Client ID");
    this.ssoClientSecret = page.getByLabel("Client secret");
    this.ssoAdd = page.getByRole("button", { name: "Add provider" });
    this.ssoRedirectUri = page.getByTestId("sso-redirect-uri");
    this.ssoStatus = this.sso.getByRole("status");
  }

  /** The enable switch of a provider. */
  ssoSwitch(name: string): Locator {
    return this.page.getByRole("switch", { name: `Enable ${name}` });
  }

  async open(): Promise<void> {
    await this.page.goto("/settings");
    await this.heading.waitFor();
    await this.save.and(this.page.locator(":enabled")).waitFor();
  }
}
