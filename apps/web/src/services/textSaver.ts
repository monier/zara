// The debounced, encrypted save of one text block (plan section 7): 400 ms after the last change,
// one save in flight at a time, flushed at once when the tab is hidden or closed. A revision
// conflict (the block changed elsewhere) re-reads the current revision and saves again: on this
// device the latest typing wins.

import { ApiError } from "./api/client";
import { getItem, type VaultItem } from "./api/vaults";
import { saveTextItem } from "./vaults";

/** Delay between the last keystroke and the save. */
export const SAVE_DELAY_MS = 400;
/** A keep-alive request carries at most 64 KiB; leave room for the encoding. */
const KEEPALIVE_MAX_DOC = 40_000;

export type SaveState = "idle" | "pending" | "saving" | "error";

export interface SaverContext {
  serverVaultId: string;
  vaultKey: CryptoKey;
  vaultId: string;
  onSaved: (item: VaultItem, seq: number) => void;
  onState: (itemId: string, state: SaveState) => void;
  /** A save the server refused for good (a limit): shown, not retried. */
  onRefused: (error: ApiError) => void;
}

export class TextSaver {
  private pending: string | null = null;
  private timer: number | null = null;
  private inflight: Promise<void> | null = null;
  private retryTimer: number | null = null;

  constructor(
    private readonly ctx: SaverContext,
    readonly itemId: string,
    /** The revision the next save is based on. */
    public rev: number,
  ) {}

  /** True while a change is waiting or being saved: remote content must not replace it. */
  get busy(): boolean {
    return this.pending !== null || this.inflight !== null;
  }

  /** Records a change and schedules its save. */
  change(doc: string): void {
    this.pending = doc;
    this.clearTimers();
    this.ctx.onState(this.itemId, "pending");
    this.timer = window.setTimeout(() => void this.flush(), SAVE_DELAY_MS);
  }

  /** Saves what is waiting now (keep-alive when the page is being hidden or closed). */
  async flush(keepalive = false): Promise<void> {
    this.clearTimers();
    while (this.inflight) await this.inflight;
    if (this.pending === null) return;
    const doc = this.pending;
    this.pending = null;
    this.inflight = this.save(doc, keepalive && doc.length < KEEPALIVE_MAX_DOC);
    try {
      await this.inflight;
    } finally {
      this.inflight = null;
    }
    if (this.pending === null) this.ctx.onState(this.itemId, "idle");
  }

  /** Stops every timer (the block was removed or the page closed after a flush). */
  dispose(): void {
    this.clearTimers();
    this.pending = null;
  }

  private clearTimers(): void {
    if (this.timer !== null) window.clearTimeout(this.timer);
    if (this.retryTimer !== null) window.clearTimeout(this.retryTimer);
    this.timer = null;
    this.retryTimer = null;
  }

  private async save(doc: string, keepalive: boolean, conflictRetried = false): Promise<void> {
    this.ctx.onState(this.itemId, "saving");
    try {
      const { item, seq } = await saveTextItem(
        this.ctx.serverVaultId,
        this.ctx.vaultKey,
        this.ctx.vaultId,
        this.itemId,
        this.rev,
        doc,
        { keepalive },
      );
      this.rev = item.rev;
      this.ctx.onSaved(item, seq);
    } catch (error) {
      if (error instanceof ApiError && error.code === "REVISION_CONFLICT" && !conflictRetried) {
        try {
          const { item } = await getItem(this.ctx.serverVaultId, this.itemId);
          this.rev = item.rev;
          return await this.save(doc, keepalive, true);
        } catch {
          // fall through to the retry below
        }
      }
      if (error instanceof ApiError && (error.status === 404 || error.status === 401)) return;
      if (error instanceof ApiError && error.status === 422) {
        this.ctx.onState(this.itemId, "error");
        this.ctx.onRefused(error);
        return;
      }
      // Keep the change and try again shortly (a dropped connection must not lose typing).
      this.pending ??= doc;
      this.ctx.onState(this.itemId, "error");
      this.retryTimer = window.setTimeout(() => void this.flush(), 2000);
    }
  }
}
