import { randomUUID } from "node:crypto";
import { existsSync } from "node:fs";
import { mkdir, readFile, rename, writeFile } from "node:fs/promises";
import path from "node:path";
import { expect } from "@playwright/test";
import { BASE_URL, RUN_DIR } from "./artifacts";

// Real restarts from inside the containerised runner, without any access to the container engine:
// the runner writes a request into its run folder's control/ directory (a host bind mount) and the
// host-side infra/local/e2e-control.sh, started by `make e2e-run` for this run, performs it on the
// e2e Compose project and answers next to it. Only allow-listed actions on `api`, `api-peer` and
// the chunk storage `s3` exist. Scenarios using it run in the `resilience` project: last, alone, one at a time.

export type Instance = "api" | "api-peer";
export const MAIN_INSTANCES: Instance[] = ["api", "api-peer"];

const CONTROL_DIR = path.join(RUN_DIR, "control");
const PEER_URL = process.env.E2E_PEER_URL ?? "http://api-peer:8080";
const INSTANCE_URLS: Record<Instance, string> = { api: BASE_URL, "api-peer": PEER_URL };

/** Asks the host for `action` and waits for its answer; fails the step when it did not succeed. */
async function control(action: string, timeout = 120_000): Promise<string> {
  await mkdir(CONTROL_DIR, { recursive: true });
  const id = path.join(CONTROL_DIR, `${Date.now()}-${randomUUID()}`);
  await writeFile(`${id}.request.tmp`, `${action}\n`);
  // Renamed into place so the host never reads half a request.
  await rename(`${id}.request.tmp`, `${id}.request`);
  const deadline = Date.now() + timeout;
  while (!existsSync(`${id}.done`)) {
    if (Date.now() > deadline) {
      throw new Error(
        `the host did not perform "${action}" — is make e2e-run's control loop running?`,
      );
    }
    await new Promise((resolve) => setTimeout(resolve, 250));
  }
  const [status, ...output] = (await readFile(`${id}.done`, "utf8")).split("\n");
  expect(status, `"${action}" on the host: ${output.join("\n")}`).toBe("0");
  return output.join("\n");
}

/** Waits until every instance answers ready again. */
export async function waitReady(instances: Instance[], timeout = 120_000): Promise<void> {
  for (const instance of instances) {
    await expect
      .poll(
        async () => {
          try {
            return (await fetch(`${INSTANCE_URLS[instance]}/api/v1/ready`)).status;
          } catch {
            return 0;
          }
        },
        { timeout, intervals: [500, 1_000] },
      )
      .toBe(200);
  }
}

/** Stops the instances (SIGTERM, then the container is gone until started). */
export async function stopInstances(instances: Instance[] = MAIN_INSTANCES): Promise<void> {
  await control(`stop ${instances.join(" ")}`);
}

/** Starts stopped instances and waits until they are ready. */
export async function startInstances(instances: Instance[] = MAIN_INSTANCES): Promise<void> {
  await control(`start ${instances.join(" ")}`);
  await waitReady(instances);
}

/** Restarts the instances' containers and waits until they are ready. */
export async function restartInstances(instances: Instance[] = MAIN_INSTANCES): Promise<void> {
  await control(`restart ${instances.join(" ")}`);
  await waitReady(instances);
}

/** Whether an instance answers at all (false while it is stopped). */
export async function answers(instance: Instance): Promise<boolean> {
  try {
    await fetch(`${INSTANCE_URLS[instance]}/api/v1/health`, { signal: AbortSignal.timeout(2_000) });
    return true;
  } catch {
    return false;
  }
}

/** Stops the chunk storage service (the `s3` gateway): every instance loses its bucket. */
export async function stopStorage(): Promise<void> {
  await control("stop s3");
}

/** Starts the stopped chunk storage and waits until every main instance is ready again. */
export async function startStorage(): Promise<void> {
  await control("start s3");
  await waitReady(MAIN_INSTANCES);
}

/** The status of an instance's readiness check (0 when it does not answer). */
export async function readiness(instance: Instance): Promise<number> {
  try {
    const response = await fetch(`${INSTANCE_URLS[instance]}/api/v1/ready`, {
      signal: AbortSignal.timeout(5_000),
    });
    return response.status;
  } catch {
    return 0;
  }
}

/** The status of an instance's liveness check (0 when it does not answer). */
export async function liveness(instance: Instance): Promise<number> {
  try {
    const response = await fetch(`${INSTANCE_URLS[instance]}/api/v1/health`, {
      signal: AbortSignal.timeout(5_000),
    });
    return response.status;
  } catch {
    return 0;
  }
}

/** The logs of `api` and `api-peer` since they were created, as the containers wrote them. */
export async function apiLogs(): Promise<string> {
  await control("logs");
  return readFile(path.join(RUN_DIR, "logs", "containers", "api.log"), "utf8");
}
