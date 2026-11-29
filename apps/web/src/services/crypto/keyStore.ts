// A small IndexedDB store for non-extractable CryptoKeys (plan section 10, browser rows): the
// owner's account key, and the viewer's vault keys by tag. The browser keeps a non-extractable key
// usable across reloads without ever exposing its bytes to script.

import { toBase64Url } from "./encoding";

const DB_NAME = "zara-keys";
const DB_VERSION = 1;
const STORE = "keys";

/** Id of the owner's account key `UK`. */
export const ACCOUNT_KEY_ID = "account";

/** Id of a viewer's vault key, by the vault's 16-byte tag. */
export function vaultKeyId(tag: Uint8Array): string {
  return `vault:${toBase64Url(tag)}`;
}

function request<T>(req: IDBRequest<T>): Promise<T> {
  return new Promise((resolve, reject) => {
    req.onsuccess = () => resolve(req.result);
    req.onerror = () => reject(req.error ?? new Error("IndexedDB request failed"));
  });
}

function openDb(): Promise<IDBDatabase> {
  const req = globalThis.indexedDB.open(DB_NAME, DB_VERSION);
  req.onupgradeneeded = () => {
    if (!req.result.objectStoreNames.contains(STORE)) req.result.createObjectStore(STORE);
  };
  return request(req);
}

async function withStore<T>(
  mode: IDBTransactionMode,
  run: (store: IDBObjectStore) => IDBRequest<T>,
): Promise<T> {
  const db = await openDb();
  try {
    const tx = db.transaction(STORE, mode);
    const result = request(run(tx.objectStore(STORE)));
    await new Promise<void>((resolve, reject) => {
      tx.oncomplete = () => resolve();
      tx.onerror = () => reject(tx.error ?? new Error("IndexedDB transaction failed"));
      tx.onabort = () => reject(tx.error ?? new Error("IndexedDB transaction aborted"));
    });
    return await result;
  } finally {
    db.close();
  }
}

/** Stores a key. Refuses an extractable key: only keys whose bytes script cannot read are kept. */
async function put(id: string, key: CryptoKey): Promise<void> {
  if (!(key instanceof CryptoKey) || key.extractable)
    throw new TypeError("Only non-extractable keys are stored");
  await withStore("readwrite", (store) => store.put(key, id));
}

/** The key stored under `id`, or `undefined`. */
async function get(id: string): Promise<CryptoKey | undefined> {
  const value: unknown = await withStore("readonly", (store) => store.get(id));
  if (value instanceof CryptoKey && !value.extractable) return value;
  return undefined;
}

/** Removes one key (a refused viewer session, a deleted vault). */
async function remove(id: string): Promise<void> {
  await withStore("readwrite", (store) => store.delete(id));
}

/** Removes every key (sign-out, or the server reporting the session ended). */
async function clear(): Promise<void> {
  await withStore("readwrite", (store) => store.clear());
}

export const keyStore = Object.freeze({ put, get, delete: remove, clear });
