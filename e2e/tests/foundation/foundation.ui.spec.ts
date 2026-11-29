import * as allure from "allure-js-commons";
import { BASE_URL } from "../../helpers/artifacts";
import { expect, test } from "../../fixtures/test";
import { ShellPage } from "../../pages/ShellPage";

test.describe("Foundation — the application shell @ui @smoke", () => {
  test.beforeEach(async () => {
    await allure.epic("Scenarios");
    await allure.feature("Foundation");
  });

  test("01 A visitor opens Zara and sees its name", async ({ page, snap, expectAccessible }) => {
    const shell = new ShellPage(page);

    await test.step("Open the home address", async () => {
      const started = Date.now();
      await shell.open("/");
      await expect(shell.heading).toHaveText("Zara");
      await expect(shell.main).toContainText("Zara");
      // Performance budget: the shell is on screen within two seconds on the e2e stack.
      expect(Date.now() - started).toBeLessThan(2_000);
      await snap("home");
    });

    await test.step("The browser tab is titled Zara", async () => {
      expect(await shell.title()).toBe("Zara");
    });

    await test.step("The page meets the accessibility checks", async () => {
      await expectAccessible(page);
    });
  });

  test("02 The viewer address opens the same application", async ({ page, snap }) => {
    const shell = new ShellPage(page);

    await test.step("Start from the home address", async () => {
      await shell.open("/");
      await expect(shell.heading).toHaveText("Zara");
      await snap("open-viewer-before");
    });

    // Since draft 6 the viewer app answers /v: an ID no vault has is "not available", and /v
    // without an ID asks for it — same application, same neutral title.
    await test.step("Open the viewer address with a vault ID in the link", async () => {
      await shell.open("/v#Ab3x-9KqT");
      await expect(shell.heading).toHaveText("This link isn't available", { timeout: 15_000 });
      await expect(page.getByText("Zara", { exact: true })).toBeVisible();
      expect(await shell.title()).toBe("Zara");
      await snap("open-viewer-after");
    });

    await test.step("The viewer address without an ID shows the same shell", async () => {
      await shell.open("/v");
      await expect(shell.heading).toHaveText("Open a vault");
      expect(await shell.title()).toBe("Zara");
    });
  });

  test("03 The page describes nothing beyond the name Zara", async ({ page, snap }) => {
    const shell = new ShellPage(page);

    await test.step("Open the home address", async () => {
      await shell.open("/");
      await snap("home");
    });

    await test.step("The document head holds only the character set, viewport, title and asset links", async () => {
      const head = await shell.headElements();

      const metas = head.filter((element) => element.tag === "meta");
      expect(metas).toHaveLength(2);
      expect(metas.map((meta) => Object.keys(meta.attributes).sort())).toEqual([
        ["charset"],
        ["content", "name"],
      ]);
      expect(metas[0].attributes.charset.toLowerCase()).toBe("utf-8");
      expect(metas[1].attributes.name).toBe("viewport");

      const titles = head.filter((element) => element.tag === "title");
      expect(titles.map((title) => title.text)).toEqual(["Zara"]);

      for (const element of head) {
        expect(["meta", "title", "link", "script"]).toContain(element.tag);
      }
      for (const link of head.filter((element) => element.tag === "link")) {
        expect(["icon", "stylesheet", "modulepreload"]).toContain(link.attributes.rel);
      }
      for (const script of head.filter((element) => element.tag === "script")) {
        expect(script.attributes.src, "no inline script").toBeTruthy();
        expect(script.text).toBe("");
      }
    });

    await test.step("No manifest, Open Graph, Twitter or description tag exists anywhere", async () => {
      await expect(page.locator('link[rel="manifest"]')).toHaveCount(0);
      await expect(page.locator('meta[property^="og:"]')).toHaveCount(0);
      await expect(page.locator('meta[name^="twitter:"]')).toHaveCount(0);
      await expect(page.locator('meta[name="description"], meta[name="keywords"]')).toHaveCount(0);
      await expect(page.locator('meta[name="application-name"]')).toHaveCount(0);
      await expect(page.locator('script[type="application/ld+json"]')).toHaveCount(0);
    });

    await test.step("The document as served carries exactly two meta tags", async () => {
      const served = await (await page.request.get("/")).text();
      expect(served.match(/<meta\b/gi) ?? []).toHaveLength(2);
      expect(served).toContain("<title>Zara</title>");
    });
  });

  test("04 Opening Zara loads nothing from another origin", async ({ page, snap }) => {
    const shell = new ShellPage(page);

    await test.step("Open the home and viewer addresses", async () => {
      await shell.open("/");
      await shell.open("/v#Ab3x-9KqT");
      await snap("viewer");
    });

    await test.step("Every request stayed on the application's own origin", async () => {
      const origin = new URL(BASE_URL).origin;
      const urls = shell.requestedUrls();
      expect(urls.length).toBeGreaterThan(0);
      expect(urls.filter((url) => new URL(url).origin !== origin)).toEqual([]);
    });
  });
});
