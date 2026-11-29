import { mkdir, writeFile } from "node:fs/promises";
import path from "node:path";
import AxeBuilder from "@axe-core/playwright";
import {
  test as base,
  expect,
  type APIRequestContext,
  type Page,
  type TestInfo,
} from "@playwright/test";
import { newClientAddress } from "../helpers/accounts";
import { BASE_URL, RUN_DIR, slug } from "../helpers/artifacts";

interface Fixtures {
  /** Screenshot of the settled screen, saved in the run folder and attached to the report. */
  snap: (name: string) => Promise<void>;
  /** This test's own client address (X-Forwarded-For), so per-address limits never couple tests. */
  clientAddress: string;
  /** API client whose every call is logged in full to logs/api/. */
  api: APIRequestContext;
  /** Another logged API client, e.g. for a second actor, address or instance. */
  newApi: (options?: { clientAddress?: string; baseURL?: string }) => Promise<APIRequestContext>;
  /** Fails when the settled screen has accessibility violations (axe, WCAG 2.2 AA). */
  expectAccessible: (page: Page) => Promise<void>;
}

/** Saves a full-page screenshot of `page` into the run folder and attaches it. */
export async function snapPage(page: Page, testInfo: TestInfo, index: number, name: string) {
  const file = path.join(
    RUN_DIR,
    "screenshots",
    `${slug(testInfo.title)}-${String(index).padStart(2, "0")}-${slug(name)}.png`,
  );
  await mkdir(path.dirname(file), { recursive: true });
  await page.screenshot({ path: file, fullPage: true });
  await testInfo.attach(name, { path: file, contentType: "image/png" });
}

function logged(context: APIRequestContext, testInfo: TestInfo, counter: { n: number }) {
  const dir = path.join(RUN_DIR, "logs", "api");
  return new Proxy(context, {
    get(target, property, receiver) {
      const value = Reflect.get(target, property, receiver);
      if (!["get", "post", "put", "delete", "fetch"].includes(String(property))) {
        return typeof value === "function" ? value.bind(target) : value;
      }
      return async (url: string, options?: Record<string, unknown>) => {
        const response = await (
          value as (u: string, o?: unknown) => ReturnType<APIRequestContext["get"]>
        ).call(target, url, options);
        counter.n += 1;
        const body = await response.text();
        const entry = {
          request: { method: String(property).toUpperCase(), url, options: options ?? null },
          response: { status: response.status(), headers: response.headers(), body },
        };
        await mkdir(dir, { recursive: true });
        const file = path.join(
          dir,
          `${slug(testInfo.title)}-${String(counter.n).padStart(2, "0")}.json`,
        );
        await writeFile(file, JSON.stringify(entry, null, 2));
        await testInfo.attach(`api call ${counter.n}`, {
          path: file,
          contentType: "application/json",
        });
        return response;
      };
    },
  });
}

export const test = base.extend<Fixtures>({
  snap: async ({ page }, use, testInfo) => {
    let index = 0;
    await use(async (name: string) => {
      index += 1;
      await snapPage(page, testInfo, index, name);
    });
  },

  clientAddress: async ({}, use) => {
    await use(newClientAddress());
  },

  extraHTTPHeaders: async ({ clientAddress }, use) => {
    await use({ "X-Forwarded-For": clientAddress });
  },

  newApi: async ({ playwright, clientAddress }, use, testInfo) => {
    const counter = { n: 0 };
    const contexts: APIRequestContext[] = [];
    await use(async (options = {}) => {
      const context = await playwright.request.newContext({
        baseURL: options.baseURL ?? BASE_URL,
        extraHTTPHeaders: { "X-Forwarded-For": options.clientAddress ?? clientAddress },
      });
      contexts.push(context);
      return logged(context, testInfo, counter);
    });
    for (const context of contexts) await context.dispose();
  },

  api: async ({ newApi }, use) => {
    await use(await newApi());
  },

  expectAccessible: async ({}, use) => {
    await use(async (page: Page) => {
      await page.evaluate(
        () => new Promise((done) => requestAnimationFrame(() => requestAnimationFrame(done))),
      );
      const results = await new AxeBuilder({ page })
        .withTags(["wcag2a", "wcag2aa", "wcag21aa", "wcag22aa"])
        .analyze();
      expect(
        results.violations.map(
          (v) => `${v.id}: ${v.help} [${v.nodes.map((n) => n.target.join(" ")).join(" | ")}]`,
        ),
      ).toEqual([]);
    });
  },
});

export { expect };
