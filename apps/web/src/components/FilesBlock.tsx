import { useCallback, useEffect, useRef, useState, type DragEvent } from "react";
import { useManifests } from "../hooks/useManifests";
import { ApiError } from "../services/api/client";
import { deleteItem, getOwnerChunk, type VaultItem } from "../services/api/vaults";
import type { FileManifest } from "../services/crypto";
import {
  matchesUnfinished,
  missingChunks,
  resumeOrRestart,
  sendFile,
  startFile,
  type StartedFile,
} from "../services/fileUpload";
import { errorMessage, formatBytes, formatSize, strings } from "../strings";
import { Button } from "./Button";
import { FileDownloadButton, ProgressBar } from "./FileDownloadButton";

interface Upload {
  file: File;
  manifest: FileManifest;
  fileKey: CryptoKey;
  received: number;
  status: "queued" | "uploading" | "retrying" | "failed";
  controller: AbortController;
}

function failure(error: unknown): string {
  return error instanceof ApiError
    ? errorMessage(error.code, error.data)
    : errorMessage("INTERNAL_SERVER_ERROR");
}

/**
 * The owner's Files block (mockup "Vault (owner)" → Files): a drop area and a file picker for
 * several files, per-file progress, three chunks in flight (one file at a time), retries with
 * backoff, Retry after a stop, Remove, and Download once complete. A file dropped again that
 * matches an unfinished upload resumes it, sending only the missing chunks.
 */
export function FilesBlock({
  serverVaultId,
  vaultKey,
  vaultId,
  items,
  fileLimit,
  onItem,
  onRemoved,
}: {
  serverVaultId: string;
  vaultKey: CryptoKey;
  vaultId: string;
  /** The vault's file items, in order (kept by the page from the server and the live stream). */
  items: VaultItem[];
  fileLimit?: number;
  /** A file item this block created or completed, with the vault's seq after the change. */
  onItem: (item: VaultItem, seq: number) => void;
  onRemoved: (itemId: string, seq: number) => void;
}) {
  const manifests = useManifests(items, vaultKey, vaultId);
  const [uploads, setUploads] = useState<Record<string, Upload>>({});
  const [message, setMessage] = useState<{ text: string; failed: boolean }>({
    text: "",
    failed: false,
  });
  const [over, setOver] = useState(false);
  const uploadsRef = useRef(uploads);
  const manifestsRef = useRef(manifests);
  const itemsRef = useRef(items);
  const queue = useRef<Promise<void>>(Promise.resolve());
  useEffect(() => {
    uploadsRef.current = uploads;
    manifestsRef.current = manifests;
    itemsRef.current = items;
  }, [uploads, manifests, items]);
  useEffect(() => () => Object.values(uploadsRef.current).forEach((u) => u.controller.abort()), []);

  const patch = useCallback((itemId: string, change: Partial<Upload> | null) => {
    setUploads((prev) => {
      if (change === null) {
        return Object.fromEntries(Object.entries(prev).filter(([id]) => id !== itemId));
      }
      const current = prev[itemId];
      return current ? { ...prev, [itemId]: { ...current, ...change } } : prev;
    });
  }, []);

  /** Queues the missing chunks of a file: files are sent one after another, 3 chunks at a time. */
  const send = useCallback(
    (itemId: string, upload: Upload, missing: number[]) => {
      setUploads((prev) => ({ ...prev, [itemId]: upload }));
      queue.current = queue.current.then(async () => {
        if (upload.controller.signal.aborted) return;
        patch(itemId, { status: "uploading" });
        try {
          // nosemgrep: javascript.express.security.audit.express-res-sendfile.express-res-sendfile -- sendFile is this app's chunk upload (services/fileUpload.ts), not Express's res.sendFile; there is no server-side file path here
          const done = await sendFile({
            serverVaultId,
            itemId,
            file: upload.file,
            fileKey: upload.fileKey,
            manifest: upload.manifest,
            missing,
            signal: upload.controller.signal,
            onProgress: (received) => patch(itemId, { received, status: "uploading" }),
            onRetry: () => patch(itemId, { status: "retrying" }),
          });
          patch(itemId, null);
          onItem(done.item, done.seq);
          setMessage({ text: strings.files.uploaded(upload.manifest.name), failed: false });
        } catch (error) {
          if (upload.controller.signal.aborted) return;
          patch(itemId, { status: "failed" });
          setMessage({ text: failure(error), failed: true });
        }
      });
    },
    [serverVaultId, onItem, patch],
  );

  const addFiles = useCallback(
    async (files: File[]) => {
      for (const file of files) {
        if (fileLimit !== undefined && file.size > fileLimit) {
          setMessage({
            text: strings.files.tooLarge(file.name, formatBytes(fileLimit)),
            failed: true,
          });
          continue;
        }
        try {
          const unfinished = itemsRef.current.find((item) => {
            const opened = manifestsRef.current[item.id];
            return (
              item.state === "uploading" &&
              !uploadsRef.current[item.id] &&
              opened &&
              matchesUnfinished(file, opened.manifest)
            );
          });
          let started: StartedFile | null = null;
          if (unfinished) {
            const opened = manifestsRef.current[unfinished.id];
            if (!opened) continue;
            // Prove it is the same file before reusing its file key (re-seal and compare).
            const decision = await resumeOrRestart({
              serverVaultId,
              vaultKey,
              vaultId,
              file,
              item: unfinished,
              manifest: opened.manifest,
              fileKey: opened.fileKey,
            });
            if (decision.kind === "resume") {
              setMessage({ text: strings.files.resumed(file.name), failed: false });
              send(
                unfinished.id,
                {
                  file,
                  manifest: opened.manifest,
                  fileKey: opened.fileKey,
                  received: decision.received,
                  status: "queued",
                  controller: new AbortController(),
                },
                decision.missing,
              );
              continue;
            }
            onRemoved(unfinished.id, decision.discardedSeq);
            setMessage({ text: strings.files.notSame(file.name), failed: false });
            started = decision.started;
          }
          started ??= await startFile(serverVaultId, vaultKey, vaultId, file);
          onItem(started.item, started.seq);
          send(
            started.item.id,
            {
              file,
              manifest: started.manifest,
              fileKey: started.fileKey,
              received: 0,
              status: "queued",
              controller: new AbortController(),
            },
            Array.from({ length: started.manifest.chunkCount }, (_, i) => i),
          );
        } catch (error) {
          setMessage({ text: failure(error), failed: true });
        }
      }
    },
    [fileLimit, serverVaultId, vaultKey, vaultId, onItem, onRemoved, send],
  );

  const retry = async (itemId: string) => {
    const upload = uploadsRef.current[itemId];
    if (!upload) return;
    try {
      const missing = await missingChunks(serverVaultId, itemId);
      send(itemId, { ...upload, status: "queued", controller: new AbortController() }, missing);
    } catch (error) {
      setMessage({ text: failure(error), failed: true });
    }
  };

  const remove = async (itemId: string) => {
    uploadsRef.current[itemId]?.controller.abort();
    patch(itemId, null);
    try {
      const { seq } = await deleteItem(serverVaultId, itemId);
      onRemoved(itemId, seq);
    } catch (error) {
      setMessage({ text: failure(error), failed: true });
    }
  };

  const onDrop = (event: DragEvent) => {
    event.preventDefault();
    setOver(false);
    void addFiles(Array.from(event.dataTransfer.files));
  };

  return (
    <section
      aria-label={strings.files.title}
      data-testid="files-block"
      className="mb-3 overflow-hidden rounded-xl border border-stone-200 bg-white dark:border-stone-800 dark:bg-stone-900"
    >
      <div className="border-b border-stone-200 px-3 py-1.5 dark:border-stone-800">
        <h2 className="text-xs font-semibold tracking-wide text-stone-600 uppercase dark:text-stone-300">
          {strings.files.title}
        </h2>
      </div>
      <div
        data-testid="drop-area"
        onDragOver={(event) => {
          event.preventDefault();
          setOver(true);
        }}
        onDragLeave={() => setOver(false)}
        onDrop={onDrop}
        className={`m-3 rounded-lg border-[1.5px] border-dashed p-5 text-center text-sm text-stone-600 dark:text-stone-300 ${over ? "border-teal-700 bg-teal-50 dark:border-teal-400 dark:bg-teal-950" : "border-stone-300 dark:border-stone-700"}`}
      >
        {strings.files.drop}
        <label className="cursor-pointer text-teal-800 underline underline-offset-2 focus-within:outline-2 focus-within:outline-offset-2 focus-within:outline-teal-700 dark:text-teal-300">
          {strings.files.browse}
          <input
            type="file"
            multiple
            className="sr-only"
            aria-label={strings.files.browseLabel}
            data-testid="file-input"
            onChange={(event) => {
              const files = Array.from(event.target.files ?? []);
              event.target.value = "";
              void addFiles(files);
            }}
          />
        </label>
        {fileLimit !== undefined && (
          <div className="mt-1 text-xs">{strings.files.hint(formatBytes(fileLimit))}</div>
        )}
      </div>
      {items.length > 0 && (
        <ul className="px-3 pb-1">
          {items.map((item) => {
            const opened = manifests[item.id];
            const name = opened
              ? opened.manifest.name
              : opened === null
                ? strings.files.unreadable
                : "";
            const upload = uploads[item.id];
            const total = item.chunkCount ?? opened?.manifest.chunkCount ?? 1;
            return (
              <li
                key={item.id}
                data-testid="file-row"
                data-state={item.state}
                className="flex flex-wrap items-center gap-2.5 border-t border-stone-200 py-2 first:border-t-0 dark:border-stone-800"
              >
                <span className="min-w-0 flex-1 truncate" data-testid="file-name">
                  {name}
                </span>
                {item.state === "ready" && opened ? (
                  <>
                    <span className="text-sm text-stone-600 dark:text-stone-300">
                      {formatSize(opened.manifest.size)}
                    </span>
                    <FileDownloadButton
                      itemId={item.id}
                      manifest={opened.manifest}
                      fileKey={opened.fileKey}
                      fetchChunk={(index, signal) =>
                        getOwnerChunk(serverVaultId, item.id, index, signal)
                      }
                      onMessage={(text, failed) => setMessage({ text, failed })}
                    />
                  </>
                ) : upload ? (
                  <>
                    <span
                      className="text-sm text-stone-600 dark:text-stone-300"
                      data-testid="upload-status"
                    >
                      {upload.status === "failed"
                        ? strings.files.failed
                        : upload.status === "retrying"
                          ? strings.files.retrying
                          : strings.files.progress(upload.received, total)}
                    </span>
                    <ProgressBar value={upload.received / total} />
                    {upload.status === "failed" && (
                      <Button
                        className="min-h-7 px-2 py-0.5 text-sm"
                        aria-label={strings.files.retryLabel(name)}
                        onClick={() => void retry(item.id)}
                      >
                        {strings.files.retry}
                      </Button>
                    )}
                  </>
                ) : item.state === "uploading" ? (
                  <span
                    className="text-sm text-stone-600 dark:text-stone-300"
                    data-testid="upload-status"
                  >
                    {strings.files.unfinished}
                  </span>
                ) : null}
                <Button
                  variant="ghost"
                  className="min-h-7 px-2 py-0.5 text-sm"
                  aria-label={strings.files.removeLabel(name)}
                  onClick={() => void remove(item.id)}
                >
                  {strings.files.remove}
                </Button>
              </li>
            );
          })}
        </ul>
      )}
      <p
        role="status"
        data-testid="files-message"
        className={`min-h-5 px-3 pb-2 text-sm ${message.failed ? "text-red-700 dark:text-red-400" : "text-stone-600 dark:text-stone-300"}`}
      >
        {message.text}
      </p>
    </section>
  );
}
