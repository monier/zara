import path from "node:path";

/** Container-side artifacts root (the bind mount). Never derived from E2E_ARTIFACTS_TARGET. */
export const ARTIFACTS_DIR = process.env.E2E_ARTIFACTS_DIR ?? path.resolve("artifacts");

/** This execution's run folder, e.g. artifacts/20261129T181500Z. */
export const RUN_ID = process.env.E2E_RUN_ID ?? "local";
export const RUN_DIR = path.join(ARTIFACTS_DIR, RUN_ID);

/** Retention: every consumer falls back to 2 (runner stacks/e2e.md → Artifact rotation). */
export const RETENTION_COUNT = Number(process.env.E2E_ARTIFACTS_RETENTION_COUNT ?? "2");

/** Run-folder name pattern: a UTC timestamp. */
export const RUN_FOLDER_PATTERN = /^\d{8}T\d{6}Z$/;

/** Where the app is reached from inside the e2e container (forwarded to the api service). */
export const BASE_URL = process.env.BASE_URL ?? "http://localhost:5600";

/** Turns a test title into a file-safe slug. */
export function slug(text: string): string {
  return text
    .normalize("NFKD")
    .replace(/[^\w]+/g, "-")
    .replace(/^-|-$/g, "")
    .toLowerCase()
    .slice(0, 80);
}
