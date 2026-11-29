import { existsSync } from "node:fs";
import { readdir } from "node:fs/promises";
import path from "node:path";
import * as allure from "allure-js-commons";
import {
  ARTIFACTS_DIR,
  RETENTION_COUNT,
  RUN_DIR,
  RUN_FOLDER_PATTERN,
  RUN_ID,
} from "../../helpers/artifacts";
import { expect, test } from "../../fixtures/test";

// The suite asserts the invariants artifact rotation depends on (runner stacks/e2e.md → The suite
// asserts its own bound). Rotation runs after the suite, so these guard its preconditions.
test.describe("Test artifact storage stays bounded @api", () => {
  test.beforeEach(async () => {
    await allure.epic("Operations");
    await allure.feature("Test artifacts");
  });

  test("01 At most two executions are kept", () => {
    expect(RETENTION_COUNT).toBeLessThanOrEqual(2);
  });

  test("02 Previous executions left behind are within the retention count", async () => {
    const entries = await readdir(ARTIFACTS_DIR, { withFileTypes: true });
    const previous = entries.filter(
      (e) => e.isDirectory() && RUN_FOLDER_PATTERN.test(e.name) && e.name !== RUN_ID,
    );
    expect(previous.length).toBeLessThanOrEqual(RETENTION_COUNT);
  });

  test("03 This execution's results live inside its own run folder", () => {
    expect(existsSync(path.join(RUN_DIR, "allure-results"))).toBe(true);
  });

  test("04 The shared dashboard results hold nothing from this execution yet", async () => {
    const shared = path.join(ARTIFACTS_DIR, "allure-results");
    const names = existsSync(shared) ? await readdir(shared) : [];
    expect(names.some((n) => n.includes(RUN_ID))).toBe(false);
  });

  test("05 Only run folders and the dashboard folders sit at the artifacts root", async () => {
    const entries = await readdir(ARTIFACTS_DIR, { withFileTypes: true });
    const unexpected = entries
      .filter((e) => !(e.isDirectory() && (RUN_FOLDER_PATTERN.test(e.name) || e.name === RUN_ID)))
      .filter((e) => !["allure-results", "allure-report", ".auth", ".gitkeep"].includes(e.name));
    expect(unexpected.map((e) => e.name)).toEqual([]);
  });
});
