// File manifests, shared by the owner page and the viewer (plan section 3.3). The manifest — name,
// type, size, chunk layout and the file key FK — is sealed under the vault key with the item AAD
// (canonical vault ID ‖ item id ‖ rev), so the server never sees a name or a type.

import type { VaultItem } from "./api/vaults";
import { decryptManifest, fromBase64Url, type NewFileManifest } from "./crypto";

/** The decrypted manifest and file key of a file item, or null when it does not authenticate. */
export function openManifest(
  vaultKey: CryptoKey,
  vaultId: string,
  item: VaultItem,
): Promise<NewFileManifest | null> {
  return decryptManifest(vaultKey, fromBase64Url(item.encPayload), {
    vaultId,
    itemId: item.id,
    rev: item.rev,
  }).catch(() => null);
}

/** The file items of a vault, in the owner's order. */
export function fileItems(items: VaultItem[]): VaultItem[] {
  return items.filter((item) => item.type === "file");
}

/** Replaces or appends an item in a list (by id), keeping the server's order. */
export function upsertItem(list: VaultItem[], item: VaultItem): VaultItem[] {
  const next = list.some((i) => i.id === item.id)
    ? list.map((i) => (i.id === item.id ? item : i))
    : [...list, item];
  return next.sort((a, b) => a.position - b.position);
}
