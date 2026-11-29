import { useEffect, useRef } from "react";

/** One event of a vault stream (plan section 7): ids and seq, never content. */
export interface StreamEvent {
  type: string;
  vaultId: string;
  seq: number;
  itemId?: string;
  /** file.progress: chunks the server holds of an unfinished file (seq does not move). */
  progress?: { received: number; chunkCount: number };
  /** Owner-only events: the vault's share counters. */
  share?: {
    viewers: number;
    failedTotal: number;
    failedAck: number;
    failedOnEpoch: number;
    pwEpoch: number;
    rotationPending: boolean;
    autoRotatedAt?: string;
  };
}

/**
 * Follows a server-sent event stream. The browser reconnects by itself after a dropped
 * connection; when the server closes it for good (an error answer), `onClosed` runs and this
 * reconnects after a pause. Every (re)connection starts with `hello` and the vault's seq from the
 * database, so the page compares and reloads when it moved — on whichever instance answered.
 */
export function useEventStream(
  url: string | null,
  types: readonly string[],
  onEvent: (event: StreamEvent) => void,
  onClosed?: () => void,
): void {
  const handler = useRef(onEvent);
  const closed = useRef(onClosed);
  useEffect(() => {
    handler.current = onEvent;
    closed.current = onClosed;
  }, [onEvent, onClosed]);

  useEffect(() => {
    if (!url) return;
    let source: EventSource | null = null;
    let retry: number | null = null;
    let stopped = false;

    const connect = () => {
      source = new EventSource(url, { withCredentials: true });
      const listener = (message: MessageEvent<string>) => {
        try {
          handler.current(JSON.parse(message.data) as StreamEvent);
        } catch {
          // a malformed event is ignored; the next hello resynchronises
        }
      };
      for (const type of types) source.addEventListener(type, listener);
      source.onerror = () => {
        if (stopped || !source || source.readyState !== EventSource.CLOSED) return;
        source.close();
        closed.current?.();
        retry = window.setTimeout(connect, 3000);
      };
    };
    connect();
    return () => {
      stopped = true;
      if (retry !== null) window.clearTimeout(retry);
      source?.close();
    };
  }, [url, types]);
}
