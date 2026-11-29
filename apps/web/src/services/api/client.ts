// The one HTTP client of the app (runner stacks/react.md → Data fetching). It owns the base path,
// the anti-forgery header on writes, the envelope unwrap and the "session ended" signal.

/** Header the API requires on every write (apps/api/internal/framework/httpx/csrf.go). */
export const CSRF_HEADER = "X-Zara-Csrf";

/** An error answer of the API: its HTTP status and machine-readable code. */
export class ApiError extends Error {
  constructor(
    readonly status: number,
    readonly code: string,
    message: string,
    /** The error's details, e.g. `{ limit }` of a limit error. */
    readonly data: unknown = null,
  ) {
    super(message);
    this.name = "ApiError";
  }
}

interface Envelope<T> {
  status: "Success" | "Error";
  code?: string;
  message: string;
  data: T;
}

let onSessionEnded: (() => void) | null = null;

/**
 * Registers the handler called when a request made with a session is answered `401`: the server
 * says the session ended, so the browser forgets its keys (plan section 10).
 */
export function setSessionEndedHandler(handler: (() => void) | null): void {
  onSessionEnded = handler;
}

export interface RequestOptions {
  /** True for calls that need the session; a `401` then means the session ended. */
  session?: boolean;
  /** Lets the request finish after the page is hidden or closed (small bodies only, < 64 KiB). */
  keepalive?: boolean;
}

/** Sends one API request and returns the envelope's `data`, or throws `ApiError`. */
export async function apiRequest<T>(
  method: "GET" | "POST" | "PUT" | "DELETE",
  path: string,
  body?: unknown,
  options: RequestOptions = {},
): Promise<T> {
  const headers: Record<string, string> = { Accept: "application/json" };
  if (method !== "GET") headers[CSRF_HEADER] = "1";
  if (body !== undefined) headers["Content-Type"] = "application/json";

  let response: Response;
  try {
    response = await fetch(`/api/v1${path}`, {
      method,
      headers,
      credentials: "same-origin",
      keepalive: options.keepalive,
      body: body === undefined ? undefined : JSON.stringify(body),
    });
  } catch {
    throw new ApiError(0, "NETWORK_ERROR", "The service could not be reached.");
  }

  let envelope: Envelope<T> | null;
  try {
    envelope = (await response.json()) as Envelope<T>;
  } catch {
    envelope = null;
  }
  if (response.ok && envelope?.status === "Success") return envelope.data;

  if (response.status === 401 && options.session) onSessionEnded?.();
  throw new ApiError(
    response.status,
    envelope?.code ?? "INTERNAL_SERVER_ERROR",
    envelope?.message ?? "Unexpected answer.",
    envelope?.data ?? null,
  );
}
