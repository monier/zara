import { useEffect, useState } from "react";
import type { VaultItem } from "../services/api/vaults";
import type { NewFileManifest } from "../services/crypto";
import { openManifest } from "../services/files";

/** Decrypted manifests of file items, by item id (re-opened only when an item changes). */
export function useManifests(
  items: VaultItem[],
  vaultKey: CryptoKey | null,
  vaultId: string | null,
): Record<string, NewFileManifest | null> {
  const [manifests, setManifests] = useState<Record<string, NewFileManifest | null>>({});
  useEffect(() => {
    if (!vaultKey || !vaultId) return;
    let live = true;
    const missing = items.filter((item) => !(item.id in manifests));
    if (missing.length === 0) return;
    void Promise.all(
      missing.map(async (item) => [item.id, await openManifest(vaultKey, vaultId, item)] as const),
    ).then((opened) => {
      if (live) setManifests((prev) => ({ ...prev, ...Object.fromEntries(opened) }));
    });
    return () => {
      live = false;
    };
  }, [items, vaultKey, vaultId, manifests]);
  return manifests;
}
