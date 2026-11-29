import { useEffect, useRef } from "react";
import { vaultEventsUrl } from "../services/api/vaults";

/** One event of the owner stream (plan section 7): ids and seq, never content. */
export interface VaultStreamEvent {
  type: string;
  vaultId: string;
  seq: number;
  itemId?: string;
}

const EVENT_TYPES = [
  "hello",
  "sync",
  "item.upserted",
  "item.deleted",
  "items.reordered",
  "vault.updated",
  "vault.gone",
];

/**
 * Follows a vault's owner stream. The browser reconnects by itself after a dropped connection; when
 * the server closes the stream for good (an error answer), this reconnects after a pause. Every
 * (re)connection starts with `hello` and the vault's seq from the database, so the page compares
 * and reloads when it moved — on whichever instance answered.
 */
export function useVaultStream(
  vaultId: string | null,
  onEvent: (event: VaultStreamEvent) => void,
): void {
  const handler = useRef(onEvent);
  useEffect(() => {
    handler.current = onEvent;
  }, [onEvent]);

  useEffect(() => {
    if (!vaultId) return;
    let source: EventSource | null = null;
    let retry: number | null = null;
    let stopped = false;

    const connect = () => {
      source = new EventSource(vaultEventsUrl(vaultId), { withCredentials: true });
      const listener = (message: MessageEvent<string>) => {
        try {
          handler.current(JSON.parse(message.data) as VaultStreamEvent);
        } catch {
          // a malformed event is ignored; the next hello resynchronises
        }
      };
      for (const type of EVENT_TYPES) source.addEventListener(type, listener);
      source.onerror = () => {
        if (stopped || !source || source.readyState !== EventSource.CLOSED) return;
        source.close();
        retry = window.setTimeout(connect, 3000);
      };
    };
    connect();
    return () => {
      stopped = true;
      if (retry !== null) window.clearTimeout(retry);
      source?.close();
    };
  }, [vaultId]);
}
