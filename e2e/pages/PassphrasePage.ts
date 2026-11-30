import type { Locator, Page } from "@playwright/test";

/** The encryption passphrase screen of a single sign-on account (mockup tab "SSO unlock"). */
export class PassphrasePage {
  readonly setHeading: Locator;
  readonly unlockHeading: Locator;
  readonly notice: Locator;
  readonly passphrase: Locator;
  readonly repeat: Locator;
  readonly set: Locator;
  readonly unlock: Locator;
  readonly error: Locator;

  constructor(page: Page) {
    this.setHeading = page.getByRole("heading", {
      level: 1,
      name: "Choose an encryption passphrase",
    });
    this.unlockHeading = page.getByRole("heading", { level: 1, name: "Encryption passphrase" });
    this.notice = page.getByText(/can't be recovered/);
    this.passphrase = page.getByLabel("Passphrase", { exact: true });
    this.repeat = page.getByLabel("Repeat passphrase");
    this.set = page.getByRole("button", { name: "Set passphrase" });
    this.unlock = page.getByRole("button", { name: "Unlock" });
    this.error = page.getByRole("alert");
  }
}
