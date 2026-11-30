import { appendFileSync, mkdirSync } from "node:fs";
import path from "node:path";
import { chromium, type BrowserContext } from "@playwright/test";
import { BASE_URL, RUN_DIR } from "./artifacts";

// Watches every browser context of the suite for two things the product promises on every screen
// (plan section 11, root AGENTS.md rule 7): the Content-Security-Policy is never violated, and no
// request leaves the application's origin. It is test code only — no product hook: a
// `securitypolicyviolation` listener added before any page script runs reports through a binding,
// Chromium's own CSP console errors are a second net (they also cover workers), and every request
// the context makes is checked against the application's origins.
//
// fixtures/test.ts fails a test that recorded a finding and appends a line per test to
// <run>/security/tests.jsonl; the Resilience scenario at the end of the run reads that file to show
// the whole suite was watched and found nothing.

export interface SecurityFinding {
  kind: "csp" | "off-origin";
  detail: string;
}

/** Browser origins the application is reached on inside the e2e container (scripts/forward.mjs). */
export const PEER_BROWSER_URL = process.env.E2E_PEER_BROWSER_URL ?? "http://localhost:5610";
export const PROXY_BROWSER_URL = process.env.E2E_PROXY_BROWSER_URL ?? "http://localhost:5620";
const APP_ORIGINS = new Set(
  [BASE_URL, PEER_BROWSER_URL, PROXY_BROWSER_URL].map((u) => new URL(u).origin),
);
/** The identity-provider simulator: a top-level navigation target of single sign-on, nothing else. */
const SIMULATOR_ORIGIN = new URL(process.env.E2E_SIMULATOR_URL ?? "http://oidc-simulator:8080")
  .origin;

let findings: SecurityFinding[] = [];
let contexts = 0;
const watched = new WeakSet<BrowserContext>();

function record(finding: SecurityFinding) {
  findings.push(finding);
}

/** Starts a test's watch: no finding and no context yet. */
export function beginWatch(): void {
  findings = [];
  contexts = 0;
}

/** Removes and returns what was recorded so far (for a scenario that provokes a violation on purpose). */
export function takeFindings(): SecurityFinding[] {
  const taken = findings;
  findings = [];
  return taken;
}

/** Ends a test's watch: writes its line to <run>/security/tests.jsonl and returns its findings. */
export function endWatch(title: string): SecurityFinding[] {
  const dir = path.join(RUN_DIR, "security");
  mkdirSync(dir, { recursive: true });
  appendFileSync(
    path.join(dir, "tests.jsonl"),
    `${JSON.stringify({ title, contexts, findings })}\n`,
  );
  return takeFindings();
}

/** Watches `context` (once): CSP violations and requests to another origin. */
export async function watchContext(context: BrowserContext): Promise<BrowserContext> {
  if (watched.has(context)) return context;
  watched.add(context);
  contexts += 1;
  await context.exposeBinding("__zaraCspViolation", (_source, detail: string) =>
    record({ kind: "csp", detail }),
  );
  await context.addInitScript(() => {
    document.addEventListener("securitypolicyviolation", (event) => {
      const report = (window as unknown as { __zaraCspViolation?: (d: string) => void })
        .__zaraCspViolation;
      report?.(
        `${event.effectiveDirective} blocked ${event.blockedURI || "(inline)"} at ${event.sourceFile}:${event.lineNumber} ${event.sample}`,
      );
    });
  });
  context.on("console", (message) => {
    if (message.type() === "error" && /Content Security Policy/i.test(message.text())) {
      record({ kind: "csp", detail: message.text() });
    }
  });
  context.on("request", (request) => {
    const url = new URL(request.url());
    if (url.protocol !== "http:" && url.protocol !== "https:") return; // blob:, data:, about:
    if (APP_ORIGINS.has(url.origin)) return;
    // Single sign-on navigates the tab to the identity provider and back: a top-level document
    // request by design, never a resource the app loads.
    if (url.origin === SIMULATOR_ORIGIN && request.resourceType() === "document") return;
    record({
      kind: "off-origin",
      detail: `${request.resourceType()} ${url.origin}${url.pathname}`,
    });
  });
  return context;
}

// Persistent contexts (the browser-restart scenarios) are created through chromium directly:
// they are watched the moment they exist.
const launchPersistentContext = chromium.launchPersistentContext.bind(chromium);
chromium.launchPersistentContext = (async (...args: Parameters<typeof launchPersistentContext>) =>
  watchContext(await launchPersistentContext(...args))) as typeof chromium.launchPersistentContext;
