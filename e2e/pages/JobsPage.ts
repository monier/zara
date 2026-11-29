import type { Locator, Page } from "@playwright/test";

/** The Jobs page (administration, mockup tab "Jobs"): two job cards, then the run history. */
export class JobsPage {
  readonly heading: Locator;
  readonly cards: Locator;
  readonly runs: Locator;
  readonly notice: Locator;

  constructor(private readonly page: Page) {
    this.heading = page.getByRole("heading", { level: 1, name: "Jobs" });
    this.cards = page.getByTestId("job-card");
    this.runs = page.getByTestId("run-row");
    this.notice = page.getByRole("status");
  }

  async open(): Promise<void> {
    await this.page.goto("/jobs");
    await this.heading.waitFor();
    await this.cards.first().waitFor();
  }

  card(name: "Vault retention" | "Account retention"): Locator {
    return this.page.getByRole("region", { name });
  }

  toggle(name: "Vault retention" | "Account retention"): Locator {
    return this.page.getByRole("switch", { name: `Enable ${name}` });
  }

  runNow(name: "Vault retention" | "Account retention"): Locator {
    return this.card(name).getByRole("button", { name: /^(Run now|Running…)$/ });
  }

  /** The history row of run `id`. */
  run(id: number): Locator {
    return this.page.locator(`[data-testid="run-row"][data-run="${id}"]`);
  }
}
