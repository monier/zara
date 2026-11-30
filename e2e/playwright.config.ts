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
  // Whole-test budget. UI scenarios sign in several accounts, each running Argon2id in the
  // browser, on a shared container VM: 20–35 s is normal, so the 30 s default fails at random.
  // Assertion timeouts are unchanged, so a broken page still fails fast.
  timeout: 90_000,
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
    // Runs first and alone, while the main instance has no account: scenario Accounts 01 creates
    // the administrator every later scenario can rely on.
    {
      name: "first-account",
      testMatch: /first-account\.ui\.spec\.ts/,
      use: { ...devices["Desktop Chrome"], locale: "en-GB" },
    },
    { name: "api", testMatch: /.*\.api\.spec\.ts/, dependencies: ["first-account"] },
    {
      name: "chromium",
      testMatch: /.*\.ui\.spec\.ts/,
      testIgnore: /first-account\.ui\.spec\.ts/,
      use: { ...devices["Desktop Chrome"], locale: "en-GB" },
      dependencies: ["first-account"],
    },
    // Instance-wide state (automatic approval, limits, the last SuperAdmin): after every other
    // project, one test at a time, so no parallel scenario sees a setting change underneath it.
    {
      name: "instance-wide",
      testMatch: /.*\.serial\.spec\.ts/,
      fullyParallel: false,
      // One worker: two serial files in parallel would overwrite each other's settings.
      workers: 1,
      use: { ...devices["Desktop Chrome"], locale: "en-GB" },
      dependencies: ["api", "chromium"],
    },
    // Real restarts of the API instances (helpers/control.ts) and the run's summaries: last of all,
    // alone, one test at a time, so a restart never cuts another scenario.
    {
      name: "resilience",
      testMatch: /.*\.restart\.spec\.ts/,
      fullyParallel: false,
      workers: 1,
      use: { ...devices["Desktop Chrome"], locale: "en-GB" },
      dependencies: ["instance-wide"],
    },
  ],
});
