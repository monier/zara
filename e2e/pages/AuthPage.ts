import type { Locator, Page } from "@playwright/test";

/** Sign in / Register: two tabs, one form, the notice, the uniform error line. */
export class AuthPage {
  readonly heading: Locator;
  readonly signInTab: Locator;
  readonly registerTab: Locator;
  readonly email: Locator;
  readonly password: Locator;
  readonly repeat: Locator;
  readonly notice: Locator;
  readonly error: Locator;
  readonly submitSignIn: Locator;
  readonly submitRegister: Locator;
  readonly lockedNotice: Locator;

  constructor(private readonly page: Page) {
    this.heading = page.getByRole("heading", { level: 1, name: "Zara" });
    this.signInTab = page.getByRole("tab", { name: "Sign in" });
    this.registerTab = page.getByRole("tab", { name: "Register" });
    this.email = page.getByLabel("Email");
    this.password = page.getByLabel("Password", { exact: true });
    this.repeat = page.getByLabel("Repeat password");
    this.notice = page.getByText("Your password never leaves this device and can't be recovered.");
    this.error = page.getByRole("alert");
    this.submitSignIn = page.getByRole("button", { name: "Sign in", exact: true });
    this.submitRegister = page.getByRole("button", { name: "Register", exact: true });
    this.lockedNotice = page.getByText("Sign in again to unlock");
  }

  /** The single sign-on button of a provider. */
  ssoButton(name: string): Locator {
    return this.page.getByRole("button", { name: `Continue with ${name}` });
  }

  /** Opens the sign-in screen (or the register tab) and waits until it settles. */
  async open(tab: "signIn" | "register" = "signIn"): Promise<void> {
    await this.page.goto(tab === "register" ? "/register" : "/signin");
    await (tab === "register" ? this.repeat : this.password).waitFor();
    await this.page.waitForLoadState("networkidle");
  }

  async fillRegistration(email: string, password: string, repeat = password): Promise<void> {
    await this.email.fill(email);
    await this.password.fill(password);
    await this.repeat.fill(repeat);
  }

  async fillSignIn(email: string, password: string): Promise<void> {
    await this.email.fill(email);
    await this.password.fill(password);
  }

  /** Registers through the form (the browser derives every key, about a second). */
  async register(email: string, password: string): Promise<void> {
    await this.open("register");
    await this.fillRegistration(email, password);
    await this.submitRegister.click();
  }

  /** Signs in through the form. */
  async signIn(email: string, password: string): Promise<void> {
    await this.open("signIn");
    await this.fillSignIn(email, password);
    await this.submitSignIn.click();
  }
}
