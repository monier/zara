import { expect, type Locator, type Page } from "@playwright/test";

/** The viewer app at /v (mockup tabs "Viewer" and "Unavailable"). */
export class ViewerPage {
  readonly gateHeading: Locator;
  readonly vaultIdField: Locator;
  readonly passwordField: Locator;
  readonly open: Locator;
  readonly message: Locator;
  readonly error: Locator;
  readonly unavailable: Locator;
  readonly name: Locator;
  readonly live: Locator;
  readonly blocks: Locator;

  constructor(private readonly page: Page) {
    this.gateHeading = page.getByRole("heading", { name: "Open a vault" });
    this.vaultIdField = page.getByLabel("Vault ID");
    this.passwordField = page.getByLabel("Password");
    this.open = page.getByRole("button", { name: /^(Open|Opening…)$/ });
    this.message = page.getByTestId("gate-message");
    this.error = page.getByRole("alert");
    this.unavailable = page.getByRole("heading", { name: "This link isn't available" });
    this.name = page.getByTestId("viewer-name");
    this.live = page.getByTestId("viewer-live");
    this.blocks = page.getByTestId("viewer-block");
  }

  /** Opens a share link and waits for the gate (or the open vault when a key is kept). */
  async goto(link: string): Promise<void> {
    await this.page.goto(link.replace(/^https?:\/\/[^/]+/, ""));
  }

  /** Waits until the gate accepts a password (the Argon2id run is done). */
  async ready(): Promise<void> {
    await expect(this.passwordField).toBeEnabled({ timeout: 30_000 });
  }

  /** Types `password` and submits. */
  async enter(password: string): Promise<void> {
    await this.ready();
    await this.passwordField.fill(password);
    await this.open.click();
  }

  /** The text of read-only block `n` (1-based). */
  block(n: number): Locator {
    return this.page.getByRole("document", { name: `Text block ${n}` });
  }
}
