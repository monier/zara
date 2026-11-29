import { useState } from "react";
import { getShareChunk } from "../services/api/share";
import type { VaultItem } from "../services/api/vaults";
import { useManifests } from "../hooks/useManifests";
import { formatSize, strings } from "../strings";
import { FileDownloadButton, ProgressBar } from "./FileDownloadButton";

/**
 * The viewer's Files block (mockup "Viewer"): every file of the vault, "uploading…" with its
 * progress while chunks arrive, then Download as soon as it is complete — live, no reload.
 */
export function SharedFiles({
  items,
  vaultKey,
  vaultId,
  tag,
}: {
  items: VaultItem[];
  vaultKey: CryptoKey;
  vaultId: string;
  tag: string;
}) {
  const manifests = useManifests(items, vaultKey, vaultId);
  const [message, setMessage] = useState<{ text: string; failed: boolean }>({
    text: "",
    failed: false,
  });
  if (items.length === 0) return null;
  return (
    <section
      aria-label={strings.files.title}
      data-testid="viewer-files"
      className="mb-3 overflow-hidden rounded-xl border border-stone-200 bg-white dark:border-stone-800 dark:bg-stone-900"
    >
      <div className="border-b border-stone-200 px-3 py-1.5 dark:border-stone-800">
        <h2 className="text-xs font-semibold tracking-wide text-stone-600 uppercase dark:text-stone-300">
          {strings.files.title}
        </h2>
      </div>
      <ul className="px-3 pb-1">
        {items.map((item) => {
          const opened = manifests[item.id];
          const name = opened
            ? opened.manifest.name
            : opened === null
              ? strings.files.unreadable
              : "";
          return (
            <li
              key={item.id}
              data-testid="file-row"
              data-state={item.state}
              className="flex items-center gap-2.5 border-t border-stone-200 py-2 first:border-t-0 dark:border-stone-800"
            >
              <span className="min-w-0 flex-1 truncate" data-testid="file-name">
                {name}
              </span>
              {item.state === "uploading" ? (
                <>
                  <span className="text-sm text-stone-600 dark:text-stone-300">
                    {strings.files.uploading}
                  </span>
                  <ProgressBar value={(item.chunksReceived ?? 0) / (item.chunkCount ?? 1)} />
                </>
              ) : opened ? (
                <>
                  <span className="text-sm text-stone-600 dark:text-stone-300">
                    {formatSize(opened.manifest.size)}
                  </span>
                  <FileDownloadButton
                    itemId={item.id}
                    manifest={opened.manifest}
                    fileKey={opened.fileKey}
                    fetchChunk={(index, signal) => getShareChunk(tag, item.id, index, signal)}
                    onMessage={(text, failed) => setMessage({ text, failed })}
                  />
                </>
              ) : null}
            </li>
          );
        })}
      </ul>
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
