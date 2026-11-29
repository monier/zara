import { randomBytes } from "node:crypto";
import { expect, type APIRequestContext, type APIResponse } from "@playwright/test";
import { CSRF, newClientAddress } from "./accounts";
import { query } from "./db";

// Viewer set-ups for the Sharing slice. An API viewer is what a browser without an account is to
// the server: a viewer cookie from hello, then attempts with a verifier. Verifiers of a browser
// vault cannot be computed here (they need the vault ID), so API viewers either send the verifier
// an API owner chose, or a random one — a counted wrong password.

type NewApi = (o?: { clientAddress?: string; baseURL?: string }) => Promise<APIRequestContext>;

/** base64url of `n` random bytes. */
export const b64url = (n: number) => randomBytes(n).toString("base64url");

/** The tag of a vault, read from the database by its server id (a browser vault's tag). */
export async function vaultTag(serverVaultId: string): Promise<string> {
  const rows = await query<{ tag: Buffer }>("SELECT tag FROM vaults WHERE id = $1", [
    serverVaultId,
  ]);
  expect(rows).toHaveLength(1);
  return rows[0].tag.toString("base64url");
}

/** The share counters of a vault, read from the database. */
export async function shareRow(serverVaultId: string) {
  const rows = await query<{
    failed_total: number;
    failed_ack: number;
    failed_on_epoch: number;
    rotation_pending: boolean;
    pw_epoch: number;
    sessions: string;
  }>(
    `SELECT failed_total, failed_ack, failed_on_epoch, rotation_pending, pw_epoch,
            (SELECT count(*) FROM viewer_sessions s WHERE s.vault_id = v.id) AS sessions
       FROM vaults v WHERE id = $1`,
    [serverVaultId],
  );
  expect(rows).toHaveLength(1);
  return { ...rows[0], sessions: Number(rows[0].sessions) };
}

/**
 * Moves the share-password clock of every API instance forward to `seconds` past the database
 * clock (settings key test.clockOffsetSeconds). The API honours it only because the e2e Compose
 * file sets ZARA_E2E_TEST_CLOCK=enabled; reset it to 0 when done.
 */
export async function setShareClockOffset(seconds: number): Promise<void> {
  await query(
    `INSERT INTO settings (key, value, created_by, updated_by) VALUES ('test.clockOffsetSeconds', to_jsonb($1::float8), 'e2e', 'e2e')
     ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value, updated_at = now(), updated_by = 'e2e'`,
    [seconds],
  );
}

function cookieFrom(response: APIResponse, name: string): string | null {
  const header = response
    .headersArray()
    .find((h) => h.name.toLowerCase() === "set-cookie" && h.value.startsWith(`${name}=`));
  return header ? header.value.split(";")[0] : null;
}

/** A browserless viewer: its own address, its viewer cookie and (after unlocking) its session. */
export class ApiViewer {
  viewerCookie: string | null = null;
  sessionCookie: string | null = null;

  constructor(
    readonly api: APIRequestContext,
    readonly tag: string,
  ) {}

  /** A new viewer on its own address (three fresh attempts, no shared per-address limits). */
  static async create(newApi: NewApi, tag: string): Promise<ApiViewer> {
    return new ApiViewer(await newApi({ clientAddress: newClientAddress() }), tag);
  }

  private cookies(): string {
    return [this.viewerCookie, this.sessionCookie].filter(Boolean).join("; ");
  }

  private headers(write: boolean): Record<string, string> {
    const headers: Record<string, string> = write ? { ...CSRF } : {};
    const cookie = this.cookies();
    if (cookie) headers.Cookie = cookie;
    return headers;
  }

  async hello(): Promise<APIResponse> {
    const response = await this.api.post(`/api/v1/share/${this.tag}/hello`, {
      headers: this.headers(true),
    });
    this.viewerCookie = cookieFrom(response, "zara_viewer") ?? this.viewerCookie;
    return response;
  }

  /** hello, expecting the vault to exist; returns its data. */
  async greet(): Promise<{
    shareSalt: string;
    pwEpoch: number;
    attemptsLeft: number;
    paused: boolean;
  }> {
    const response = await this.hello();
    expect(response.status(), await response.text()).toBe(200);
    return (await response.json()).data;
  }

  async unlock(verifier: string, pwEpoch = 1): Promise<APIResponse> {
    const response = await this.api.post(`/api/v1/share/${this.tag}/unlock`, {
      headers: this.headers(true),
      data: { pwEpoch, verifier },
    });
    this.sessionCookie = cookieFrom(response, "zara_share") ?? this.sessionCookie;
    return response;
  }

  /** One counted wrong password from this viewer (a random verifier). */
  async fail(pwEpoch = 1): Promise<APIResponse> {
    if (!this.viewerCookie) await this.greet();
    return this.unlock(b64url(32), pwEpoch);
  }

  read(path = ""): Promise<APIResponse> {
    return this.api.get(`/api/v1/share/${this.tag}${path}`, { headers: this.headers(false) });
  }
}

/** `n` failed attempts, each from a new viewer (a viewer has only three). */
export async function failFromNewViewers(newApi: NewApi, tag: string, n: number, pwEpoch = 1) {
  for (let i = 0; i < n; i++) {
    const viewer = await ApiViewer.create(newApi, tag);
    await viewer.greet();
    const response = await viewer.fail(pwEpoch);
    expect(response.status(), await response.text()).toBe(401);
  }
}

export interface SseEvent {
  event: string;
  id: string;
  data: Record<string, unknown> & { seq?: number; type?: string; itemId?: string };
}

/** Opens a stream with Node's fetch (`Cookie` given) and collects its events in the background. */
export async function openSse(baseURL: string, path: string, cookie: string) {
  const controller = new AbortController();
  const response = await fetch(`${baseURL}${path}`, {
    headers: { Cookie: cookie, Accept: "text/event-stream", "X-Forwarded-For": newClientAddress() },
    signal: controller.signal,
  });
  const events: SseEvent[] = [];
  let ended = false;
  let buffer = "";
  const pump = (async () => {
    if (!response.body) return;
    const decoder = new TextDecoder();
    try {
      for await (const chunk of response.body as unknown as AsyncIterable<Uint8Array>) {
        buffer += decoder.decode(chunk, { stream: true });
        let end: number;
        while ((end = buffer.indexOf("\n\n")) >= 0) {
          const block = buffer.slice(0, end);
          buffer = buffer.slice(end + 2);
          const fields = Object.fromEntries(
            block
              .split("\n")
              .filter((line) => line && !line.startsWith(":"))
              .map((line) => [line.slice(0, line.indexOf(":")), line.slice(line.indexOf(":") + 2)]),
          );
          if (fields.event)
            events.push({ event: fields.event, id: fields.id, data: JSON.parse(fields.data) });
        }
      }
    } catch {
      // aborted
    } finally {
      ended = true;
    }
  })();
  return {
    status: response.status,
    events,
    get ended() {
      return ended;
    },
    /** Waits until an event matches `predicate`, at most `timeout` ms; returns it or undefined. */
    async waitFor(predicate: (e: SseEvent) => boolean, timeout = 5_000) {
      const until = Date.now() + timeout;
      while (Date.now() < until) {
        const hit = events.find(predicate);
        if (hit) return hit;
        await new Promise((r) => setTimeout(r, 20));
      }
      return undefined;
    },
    async close() {
      controller.abort();
      await pump;
    },
  };
}

/** The viewer stream of an API viewer. */
export function openViewerStream(baseURL: string, viewer: ApiViewer) {
  return openSse(
    baseURL,
    `/api/v1/share/${viewer.tag}/events`,
    [viewer.viewerCookie, viewer.sessionCookie].filter(Boolean).join("; "),
  );
}
