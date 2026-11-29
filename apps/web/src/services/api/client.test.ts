import { afterEach, describe, expect, it, vi } from "vitest";
import { ApiError, CSRF_HEADER, apiRequest, setSessionEndedHandler } from "./client";

function answer(status: number, body: unknown) {
  const fetchMock = vi.fn<(url: string, init?: RequestInit) => Promise<Response>>(
    async () => new Response(JSON.stringify(body), { status }),
  );
  vi.stubGlobal("fetch", fetchMock);
  return fetchMock;
}

afterEach(() => {
  vi.unstubAllGlobals();
  setSessionEndedHandler(null);
});

describe("apiRequest", () => {
  it("unwraps the envelope and sends the anti-forgery header on writes only", async () => {
    const fetchMock = answer(200, { status: "Success", message: "OK", data: { a: 1 } });
    await expect(apiRequest("POST", "/auth/login", { email: "x" })).resolves.toEqual({ a: 1 });
    const [url, init] = fetchMock.mock.calls[0];
    expect(url).toBe("/api/v1/auth/login");
    expect((init?.headers as Record<string, string>)[CSRF_HEADER]).toBe("1");
    expect(init?.credentials).toBe("same-origin");

    await apiRequest("GET", "/auth/me");
    expect(
      (fetchMock.mock.calls[1][1]?.headers as Record<string, string>)[CSRF_HEADER],
    ).toBeUndefined();
  });

  it("throws the error code and reports an ended session only for session calls", async () => {
    const ended = vi.fn();
    setSessionEndedHandler(ended);
    answer(401, { status: "Error", code: "INVALID_CREDENTIALS", message: "no", data: null });
    await expect(apiRequest("POST", "/auth/login", {})).rejects.toMatchObject({
      status: 401,
      code: "INVALID_CREDENTIALS",
    });
    expect(ended).not.toHaveBeenCalled();

    answer(401, { status: "Error", code: "UNAUTHORIZED", message: "no", data: null });
    await expect(
      apiRequest("GET", "/auth/me", undefined, { session: true }),
    ).rejects.toBeInstanceOf(ApiError);
    expect(ended).toHaveBeenCalledOnce();
  });

  it("reports a network failure with its own code", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(async () => Promise.reject(new TypeError("offline"))),
    );
    await expect(apiRequest("GET", "/config")).rejects.toMatchObject({ code: "NETWORK_ERROR" });
  });
});
