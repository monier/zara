import { vaultEventsUrl } from "../services/api/vaults";
import { useEventStream, type StreamEvent } from "./useEventStream";

export type VaultStreamEvent = StreamEvent;

const OWNER_EVENT_TYPES = [
  "hello",
  "sync",
  "item.upserted",
  "item.deleted",
  "items.reordered",
  "vault.updated",
  "vault.gone",
  "file.progress",
  "share.rotated",
  "attempts.changed",
  "rotation.required",
  "viewers.changed",
] as const;

/** Follows a vault's owner stream (plan section 7), owner-only share events included. */
export function useVaultStream(
  vaultId: string | null,
  onEvent: (event: VaultStreamEvent) => void,
): void {
  useEventStream(vaultId ? vaultEventsUrl(vaultId) : null, OWNER_EVENT_TYPES, onEvent);
}
