import * as allure from "allure-js-commons";
import { expect, test } from "../../fixtures/test";

// @api: health and readiness are consumed by orchestrators and monitoring, and the response headers
// and refusals below are contract guarantees no screen can show (runner stacks/e2e.md → Choosing
// the surface).

const securityHeaders: Record<string, string> = {
  "content-security-policy":
    "default-src 'self'; script-src 'self' 'wasm-unsafe-eval'; style-src 'self'; img-src 'self' blob:; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'",
  "referrer-policy": "no-referrer",
  "x-content-type-options": "nosniff",
  "cross-origin-opener-policy": "same-origin",
  "x-robots-tag": "noindex",
};

test.describe("Foundation — service contract @api", () => {
  test.beforeEach(async () => {
    await allure.epic("Scenarios");
    await allure.feature("Foundation");
  });

  test("05 The service reports itself healthy with its database and its file storage, in the standard answer format", async ({
    api,
  }) => {
    await test.step("Ask for health", async () => {
      const response = await api.get("/api/v1/health");
      expect(response.status()).toBe(200);
      const body = await response.json();
      expect(body).toMatchObject({
        status: "Success",
        message: "OK",
        data: {
          app: "zara-api",
          state: "Healthy",
          dependencies: [
            { name: "postgres", available: true },
            { name: "s3", available: true },
          ],
        },
      });
      expect(body.data.version).toMatch(/^\d+\.\d+\.\d+$/);
    });

    await test.step("Ask for readiness", async () => {
      const response = await api.get("/api/v1/ready");
      expect(response.status()).toBe(200);
      expect(await response.json()).toEqual({
        status: "Success",
        message: "OK",
        data: { ready: true },
      });
    });
  });

  test("06 An unknown service address is answered as not found, never with the application page", async ({
    api,
  }) => {
    for (const path of ["/api/v1/does-not-exist", "/api/v2/health", "/api/", "/api"]) {
      await test.step(`Ask for ${path}`, async () => {
        const response = await api.get(path);
        expect(response.status()).toBe(404);
        expect(response.headers()["content-type"]).toContain("application/json");
        expect(await response.json()).toEqual({
          status: "Error",
          code: "NOT_FOUND",
          message: "No such route.",
          data: null,
        });
      });
    }
  });

  test("07 Every answer carries the protective headers, and service answers are never cached", async ({
    api,
  }) => {
    const home = await api.get("/");
    const html = await home.text();
    const assets = [...html.matchAll(/(?:src|href)="(\/assets\/[^"]+)"/g)].map((match) => match[1]);
    expect(assets.length).toBeGreaterThan(0);

    const pages = ["/", "/v", "/favicon.svg", ...assets];
    const service = ["/api/v1/health", "/api/v1/ready", "/api/v1/does-not-exist"];

    for (const path of [...pages, ...service]) {
      await test.step(`Headers of ${path}`, async () => {
        const response = await api.get(path);
        const headers = response.headers();
        for (const [name, value] of Object.entries(securityHeaders)) {
          expect(headers[name], `${name} on ${path}`).toBe(value);
        }
        expect(headers["strict-transport-security"], `HSTS on ${path}`).toMatch(/^max-age=\d+/);
        expect(headers["server"], `no Server header on ${path}`).toBeUndefined();
        if (service.includes(path)) {
          expect(headers["cache-control"], `cache on ${path}`).toBe("no-store");
        }
      });
    }
  });

  test("08 Attempts to read server files or write through the application address are refused", async ({
    api,
  }) => {
    await test.step("A path climbing out of the application folder gets the application page", async () => {
      for (const path of [
        "/assets/..%2f..%2f..%2f..%2fetc%2fpasswd",
        "/..%2f..%2fetc%2fpasswd",
        "/v/..%2f..%2f..%2fproc%2fself%2fenviron",
      ]) {
        const response = await api.get(path);
        const body = await response.text();
        expect(response.status(), path).toBe(200);
        expect(body, path).toContain("<title>Zara</title>");
        expect(body, path).not.toContain("root:");
        expect(body, path).not.toContain("APP_SECRET");
      }
    });

    await test.step("Writing to the application address is refused with the standard answer", async () => {
      const response = await api.post("/", { data: { anything: true } });
      expect(response.status()).toBe(405);
      expect(await response.json()).toMatchObject({ status: "Error", code: "METHOD_NOT_ALLOWED" });
    });

    await test.step("Writing to a read-only service address is refused with the standard answer", async () => {
      const response = await api.post("/api/v1/health", { data: {} });
      expect(response.status()).toBe(405);
      expect(await response.json()).toMatchObject({ status: "Error", code: "METHOD_NOT_ALLOWED" });
    });
  });
});
