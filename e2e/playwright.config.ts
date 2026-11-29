import path from "node:path";
import { defineConfig, devices } from "@playwright/test";
import { BASE_URL, RUN_DIR } from "./helpers/artifacts";

// Every output goes into this execution's run folder (artifacts/<E2E_RUN_ID>/), never elsewhere.
export default defineConfig({
  testDir: "./tests",
  outputDir: path.join(RUN_DIR, "videos"),
  fullyParallel: true,
  forbidOnly: true,
  retries: 0,
  reporter: [
    ["list"],
    ["html", { outputFolder: path.join(RUN_DIR, "reports"), open: "never" }],
    ["allure-playwright", { resultsDir: path.join(RUN_DIR, "allure-results") }],
  ],
  use: {
    baseURL: BASE_URL,
    video: "on",
    screenshot: "on",
    trace: "retain-on-failure",
  },
  projects: [
    { name: "api", testMatch: /.*\.api\.spec\.ts/ },
    {
      name: "chromium",
      testMatch: /.*\.ui\.spec\.ts/,
      use: { ...devices["Desktop Chrome"], locale: "en-GB" },
    },
  ],
});
