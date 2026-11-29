import { useSyncExternalStore } from "react";
import { subscribe } from "../services/navigation";

/** The current location path, re-rendering on every navigation. */
export function usePath(): string {
  return useSyncExternalStore(subscribe, () => window.location.pathname);
}
