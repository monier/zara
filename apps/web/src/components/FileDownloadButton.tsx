import { useEffect, useRef, useState } from "react";
import type { FileManifest } from "../services/crypto";
import {
  DecryptionError,
  DownloadCancelled,
  DownloadUnsupported,
  downloadFile,
} from "../services/fileDownload";
import { strings } from "../strings";
import { Button } from "./Button";

/**
 * Download of one complete file, for the owner and the viewer: verifies every chunk as it is
 * decrypted, shows progress, can be cancelled, and saves nothing when a chunk fails (plan 3.4).
 * No upload code: the viewer's chunk imports this.
 */
export function FileDownloadButton({
  itemId,
  manifest,
  fileKey,
  fetchChunk,
  onMessage,
}: {
  itemId: string;
  manifest: FileManifest;
  fileKey: CryptoKey;
  fetchChunk: (index: number, signal: AbortSignal) => Promise<Uint8Array>;
  /** Announces the outcome (saved, cancelled, failed) in the page's status line. */
  onMessage: (message: string, failed: boolean) => void;
}) {
  const [progress, setProgress] = useState<number | null>(null);
  const controller = useRef<AbortController | null>(null);

  useEffect(() => () => controller.current?.abort(), []);

  const start = () => {
    const abort = new AbortController();
    controller.current = abort;
    setProgress(0);
    // Called straight from the click: the save picker needs the gesture.
    downloadFile({
      manifest,
      fileKey,
      itemId,
      fetchChunk,
      signal: abort.signal,
      onProgress: (done, total) => setProgress(done / Math.max(total, 1)),
    })
      .then(() => onMessage(strings.files.saved(manifest.name), false))
      .catch((error: unknown) => {
        if (error instanceof DownloadCancelled) onMessage(strings.files.cancelled, false);
        else if (error instanceof DownloadUnsupported) onMessage(strings.files.unsupported, true);
        else if (error instanceof DecryptionError) onMessage(strings.files.tampered, true);
        else onMessage(strings.files.downloadFailed, true);
      })
      .finally(() => {
        controller.current = null;
        setProgress(null);
      });
  };

  if (progress === null) {
    return (
      <Button
        className="min-h-7 px-2 py-0.5 text-sm"
        aria-label={strings.files.downloadLabel(manifest.name)}
        onClick={start}
      >
        {strings.files.download}
      </Button>
    );
  }
  const percent = strings.files.progress(Math.round(progress * 100), 100);
  return (
    <span className="flex items-center gap-2">
      <span className="text-sm text-stone-600 dark:text-stone-300" data-testid="download-progress">
        {strings.files.downloading(percent)}
      </span>
      <Button
        variant="ghost"
        className="min-h-7 px-2 py-0.5 text-sm"
        aria-label={strings.files.cancelLabel(manifest.name)}
        onClick={() => controller.current?.abort()}
      >
        {strings.files.cancel}
      </Button>
    </span>
  );
}

/** A thin progress bar (decorative: the text next to it carries the value). */
export function ProgressBar({ value }: { value: number }) {
  return (
    <span
      aria-hidden="true"
      className="inline-block h-1 w-24 overflow-hidden rounded-full bg-stone-200 dark:bg-stone-700"
    >
      <span
        className="block h-full bg-teal-700 transition-[width] motion-reduce:transition-none dark:bg-teal-400"
        style={{ width: `${Math.round(Math.min(Math.max(value, 0), 1) * 100)}%` }}
      />
    </span>
  );
}
