import type { Locator, Page, Request } from "@playwright/test";

/** One element of the document head, as the browser holds it. */
export interface HeadElement {
  tag: string;
  attributes: Record<string, string>;
  text: string;
}

/** The application shell: the page every route of the web app starts from. */
export class ShellPage {
  readonly heading: Locator;
  readonly main: Locator;
  private readonly requests: Request[] = [];

  constructor(private readonly page: Page) {
    this.heading = page.getByRole("heading", { level: 1 });
    this.main = page.getByRole("main");
    page.on("request", (request) => this.requests.push(request));
  }

  /** Opens a path of the web app (for example `/` or `/v#Ab3x-9KqT`) and waits until it settles. */
  async open(path = "/"): Promise<void> {
    await this.page.goto(path);
    await this.heading.waitFor();
    await this.page.waitForLoadState("networkidle");
  }

  title(): Promise<string> {
    return this.page.title();
  }

  /** Every element directly under <head>, with its attributes. */
  headElements(): Promise<HeadElement[]> {
    return this.page.evaluate(() =>
      Array.from(document.head.children).map((element) => ({
        tag: element.tagName.toLowerCase(),
        attributes: Object.fromEntries(
          Array.from(element.attributes).map((attribute) => [attribute.name, attribute.value]),
        ),
        text: element.textContent ?? "",
      })),
    );
  }

  /** The URL of every request the page made since this object was created. */
  requestedUrls(): string[] {
    return this.requests.map((request) => request.url());
  }
}
