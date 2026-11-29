import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ApiError } from "./api/client";

const saveTextItem = vi.fn();
const getItem = vi.fn();
vi.mock("./vaults", () => ({ saveTextItem: (...args: unknown[]) => saveTextItem(...args) }));
vi.mock("./api/vaults", () => ({ getItem: (...args: unknown[]) => getItem(...args) }));

const { TextSaver, SAVE_DELAY_MS } = await import("./textSaver");

function newSaver(rev = 1) {
  const ctx = {
    serverVaultId: "v",
    vaultKey: {} as CryptoKey,
    vaultId: "Ab3x9KqT",
    onSaved: vi.fn(),
    onState: vi.fn(),
    onRefused: vi.fn(),
  };
  return { saver: new TextSaver(ctx, "i", rev), ctx };
}

const saved = (rev: number, seq: number) => ({ item: { id: "i", rev }, seq });

beforeEach(() => {
  vi.useFakeTimers();
  saveTextItem.mockReset();
  getItem.mockReset();
});
afterEach(() => vi.useRealTimers());

describe("TextSaver", () => {
  it("saves once, 400 ms after the last change, as the revision after the current one", async () => {
    saveTextItem.mockResolvedValue(saved(2, 5));
    const { saver, ctx } = newSaver();
    saver.change("a");
    saver.change("ab");
    await vi.advanceTimersByTimeAsync(SAVE_DELAY_MS - 1);
    expect(saveTextItem).not.toHaveBeenCalled();
    expect(saver.busy).toBe(true);
    await vi.advanceTimersByTimeAsync(1);
    expect(saveTextItem).toHaveBeenCalledTimes(1);
    expect(saveTextItem.mock.calls[0].slice(3, 6)).toEqual(["i", 1, "ab"]);
    expect(ctx.onSaved).toHaveBeenCalledWith({ id: "i", rev: 2 }, 5);
    expect(saver.rev).toBe(2);
    expect(saver.busy).toBe(false);
  });

  it("flushes at once with keep-alive when the page is hidden", async () => {
    saveTextItem.mockResolvedValue(saved(2, 5));
    const { saver } = newSaver();
    saver.change("typed");
    await saver.flush(true);
    expect(saveTextItem.mock.calls[0][6]).toEqual({ keepalive: true });
    await vi.advanceTimersByTimeAsync(SAVE_DELAY_MS * 2);
    expect(saveTextItem).toHaveBeenCalledTimes(1);
  });

  it("on a revision conflict re-reads the revision and saves the local typing again", async () => {
    saveTextItem
      .mockRejectedValueOnce(new ApiError(409, "REVISION_CONFLICT", "changed"))
      .mockResolvedValueOnce(saved(8, 9));
    getItem.mockResolvedValue({ item: { id: "i", rev: 7 } });
    const { saver } = newSaver(3);
    saver.change("mine");
    await saver.flush();
    expect(saveTextItem.mock.calls[1].slice(4, 6)).toEqual([7, "mine"]);
    expect(saver.rev).toBe(8);
  });

  it("keeps the change and retries after a network failure, but never retries a refused limit", async () => {
    saveTextItem.mockRejectedValueOnce(new ApiError(0, "NETWORK_ERROR", "down"));
    saveTextItem.mockResolvedValueOnce(saved(2, 3));
    const { saver, ctx } = newSaver();
    saver.change("kept");
    await saver.flush();
    expect(ctx.onState).toHaveBeenLastCalledWith("i", "error");
    await vi.advanceTimersByTimeAsync(2000);
    expect(saveTextItem).toHaveBeenCalledTimes(2);
    expect(saveTextItem.mock.calls[1][5]).toBe("kept");

    const refused = new ApiError(422, "TEXT_TOO_LARGE", "big", { limit: 4194304 });
    saveTextItem.mockRejectedValueOnce(refused);
    saver.change("huge");
    await saver.flush();
    expect(ctx.onRefused).toHaveBeenCalledWith(refused);
    await vi.advanceTimersByTimeAsync(5000);
    expect(saveTextItem).toHaveBeenCalledTimes(3);
  });
});
