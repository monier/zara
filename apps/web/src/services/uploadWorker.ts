// The upload encryption worker (plan section 3.4): reads one 4 MiB slice of the file and seals it,
// off the page's thread, so the page stays responsive during a large upload. It never holds more
// than the chunks asked for; the ciphertext is transferred back, not copied.

import type { FileManifest } from "./crypto";
import { encryptFileChunk } from "./crypto/chunks";

export interface InitMessage {
  type: "init";
  file: Blob;
  fileKey: CryptoKey;
  itemId: string;
  manifest: FileManifest;
}

export interface EncryptMessage {
  type: "encrypt";
  id: number;
  index: number;
}

export type WorkerReply = { id: number; ciphertext: ArrayBuffer } | { id: number; error: string };

interface WorkerScope {
  onmessage: ((event: MessageEvent<InitMessage | EncryptMessage>) => void) | null;
  postMessage(message: WorkerReply, transfer?: Transferable[]): void;
}

const scope = self as unknown as WorkerScope;
let context: InitMessage | null = null;

scope.onmessage = (event) => {
  const message = event.data;
  if (message.type === "init") {
    context = message;
    return;
  }
  const current = context;
  if (!current) {
    scope.postMessage({ id: message.id, error: "not initialised" });
    return;
  }
  encryptFileChunk(current.file, current.fileKey, current.itemId, current.manifest, message.index)
    .then(({ ciphertext }) => {
      scope.postMessage({ id: message.id, ciphertext: ciphertext.buffer }, [ciphertext.buffer]);
    })
    .catch((error: unknown) => {
      scope.postMessage({ id: message.id, error: error instanceof Error ? error.name : "error" });
    });
};
