import { useCallback, useEffect, useId, useRef, useState } from "react";
import { AppHeader } from "../components/AppHeader";
import { Button } from "../components/Button";
import { ConfirmDialog } from "../components/ConfirmDialog";
import { FilesBlock } from "../components/FilesBlock";
import { FormError } from "../components/FormError";
import { Link } from "../components/Link";
import { TextBlock } from "../components/TextBlock";
import { useNow } from "../hooks/useNow";
import { useVaultStream, type VaultStreamEvent } from "../hooks/useVaultStream";
import type { Account } from "../services/api/auth";
import { ApiError } from "../services/api/client";
import {
  ackVault,
  deleteItem,
  deleteVault,
  getItem,
  getVault,
  reorderItems,
  type VaultDetail,
  type VaultItem,
} from "../services/api/vaults";
import { buildShareLink } from "../services/crypto";
import { fileItems, upsertItem } from "../services/files";
import { navigate } from "../services/navigation";
import { TextSaver, type SaveState } from "../services/textSaver";
import {
  EMPTY_DOCUMENT,
  changeExpiry,
  createTextItem,
  openText,
  openVault,
  renameVault,
  rotateSharePassword,
  type OpenedVault,
} from "../services/vaults";
import { strings } from "../strings";
import { formatTimeLeft, formatWhen } from "../utils/time";
import { failureMessage } from "./VaultsPage";

interface Block {
  id: string;
  /** The revision whose content this block last showed. */
  rev: number;
  initialDoc: string;
  remote: { doc: string; version: number };
}

const HOUR = 3_600_000;
/** The owner is warned when failed_total − failed_ack exceeds this (plan section 6.2). */
const WARNING_THRESHOLD = 10;
const DURATIONS = [1, 5, 12, 24, 72];

async function decryptItems(opened: OpenedVault, items: VaultItem[]) {
  const texts = items.filter((item) => item.type === "text");
  return Promise.all(
    texts.map(async (item) => {
      let doc = EMPTY_DOCUMENT;
      try {
        doc = await openText(opened.vaultKey, opened.vaultId, item);
      } catch {
        // a block that does not authenticate shows empty rather than breaking the page
      }
      return { item, doc };
    }),
  );
}

/**
 * The share link in full, never shortened: people also read it from this screen and type it. The
 * address wraps when it must; the vault ID is larger and never splits. Everything stays inline, so
 * selecting the link by hand copies it without a line break.
 */
function ShareLink({ link, onCopied }: { link: string; onCopied: () => void }) {
  const idStart = link.indexOf("#") + 1;
  return (
    <>
      <div className="flex items-center justify-between gap-2">
        <p className="text-xs font-semibold tracking-wide text-stone-600 uppercase dark:text-stone-300">
          {strings.vault.link}
        </p>
        <Button
          className="min-h-7 px-2 py-0.5 text-sm"
          aria-label={strings.vault.copyLink}
          onClick={() => {
            void navigator.clipboard?.writeText(link).catch(() => undefined);
            onCopied();
          }}
        >
          {strings.vault.copy}
        </Button>
      </div>
      <p
        data-testid="share-link"
        className="mt-1.5 rounded-lg bg-stone-100 px-2.5 py-1.5 font-mono text-sm [overflow-wrap:anywhere] slashed-zero dark:bg-stone-800"
      >
        {link.slice(0, idStart)}
        <span
          data-testid="share-link-id"
          className="inline-block text-xl font-bold tracking-wider whitespace-nowrap"
        >
          {link.slice(idStart)}
        </span>
      </p>
    </>
  );
}

/**
 * The owner's vault page (mockup tab "Vault (owner)"): editable name, text blocks with the Tiptap
 * editor, add / remove / reorder, debounced encrypted saves flushed when the tab is hidden, the
 * side panel with the short link, the password, the expiry and its countdown, and "Delete vault
 * now". Changes made in another tab or device arrive live through the owner stream.
 */
export default function VaultPage({
  id,
  account,
  onSignOut,
}: {
  id: string;
  account: Account;
  onSignOut: () => void;
}) {
  const [vault, setVault] = useState<VaultDetail | null>(null);
  const [opened, setOpened] = useState<OpenedVault | null>(null);
  const [blocks, setBlocks] = useState<Block[]>([]);
  const [files, setFiles] = useState<VaultItem[]>([]);
  const filesRef = useRef<VaultItem[]>([]);
  const [status, setStatus] = useState<"loading" | "ready" | "gone">("loading");
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");
  const [name, setName] = useState("");
  const [saveStates, setSaveStates] = useState<Record<string, SaveState>>({});
  const [savedOnce, setSavedOnce] = useState(false);
  const [confirmDelete, setConfirmDelete] = useState(false);
  const [busy, setBusy] = useState(false);
  const [rotating, setRotating] = useState(false);
  const rotatingRef = useRef(false);
  const now = useNow(1000);
  const expiryId = useId();

  const lastSeq = useRef(0);
  const savers = useRef(new Map<string, TextSaver>());
  const queue = useRef<Promise<void>>(Promise.resolve());
  const vaultRef = useRef<VaultDetail | null>(null);
  const openedRef = useRef<OpenedVault | null>(null);
  const nameDirty = useRef(false);
  const nameTimer = useRef<number | null>(null);
  const noteSeqRef = useRef<(seq: number) => void>(() => undefined);

  const gone = useCallback(() => {
    savers.current.forEach((saver) => saver.dispose());
    savers.current.clear();
    setStatus("gone");
  }, []);

  const saverFor = useCallback(
    (opened: OpenedVault, item: VaultItem): TextSaver => {
      let saver = savers.current.get(item.id);
      if (!saver) {
        saver = new TextSaver(
          {
            serverVaultId: id,
            vaultKey: opened.vaultKey,
            vaultId: opened.vaultId,
            onSaved: (saved, seq) => {
              setBlocks((prev) =>
                prev.map((b) => (b.id === saved.id ? { ...b, rev: saved.rev } : b)),
              );
              setSavedOnce(true);
              noteSeqRef.current(seq);
            },
            onState: (itemId, state) => setSaveStates((prev) => ({ ...prev, [itemId]: state })),
            onRefused: (e) => setError(failureMessage(e)),
          },
          item.id,
          item.rev,
        );
        savers.current.set(item.id, saver);
      }
      return saver;
    },
    [id],
  );

  /** Reads the whole vault again and merges it, keeping blocks with unsaved typing as they are. */
  const reload = useCallback(async () => {
    try {
      const { vault: detail } = await getVault(id);
      let openedNow = openedRef.current ?? (await openVault(detail));
      if (vaultRef.current && vaultRef.current.pwEpoch !== detail.pwEpoch) {
        // Another tab or device changed the password: show the new one.
        openedNow = { ...openedNow, password: (await openVault(detail)).password };
      }
      const docs = await decryptItems(openedNow, detail.items);
      openedRef.current = openedNow;
      vaultRef.current = detail;
      lastSeq.current = detail.seq;
      setOpened(openedNow);
      setVault(detail);
      filesRef.current = fileItems(detail.items);
      setFiles(filesRef.current);
      if (!nameDirty.current) {
        const fresh = await openVault(detail);
        setName(fresh.name);
      }
      const present = new Set(docs.map(({ item }) => item.id));
      savers.current.forEach((saver, itemId) => {
        if (!present.has(itemId)) {
          saver.dispose();
          savers.current.delete(itemId);
        }
      });
      setBlocks((prev) =>
        docs.map(({ item, doc }) => {
          const saver = saverFor(openedNow, item);
          const old = prev.find((b) => b.id === item.id);
          if (!old)
            return { id: item.id, rev: item.rev, initialDoc: doc, remote: { doc, version: 0 } };
          if (saver.busy || old.rev >= item.rev) return old;
          saver.rev = item.rev;
          return { ...old, rev: item.rev, remote: { doc, version: old.remote.version + 1 } };
        }),
      );
      setStatus("ready");
    } catch (e) {
      if (e instanceof ApiError && e.status === 404) gone();
      else setError(failureMessage(e));
    }
  }, [id, gone, saverFor]);

  const enqueue = useCallback((task: () => Promise<void>) => {
    queue.current = queue.current.then(task).catch(() => undefined);
  }, []);

  /** Our own change came back with `seq`: follow it, or reload when someone else moved in between. */
  const noteSeq = useCallback(
    (seq: number) => {
      if (seq === lastSeq.current + 1) lastSeq.current = seq;
      else if (seq > lastSeq.current) enqueue(reload);
    },
    [enqueue, reload],
  );
  useEffect(() => {
    noteSeqRef.current = noteSeq;
  }, [noteSeq]);

  const applyUpsert = useCallback(
    async (itemId: string) => {
      const openedNow = openedRef.current;
      if (!openedNow) return;
      const { item } = await getItem(id, itemId);
      if (item.type === "file") {
        filesRef.current = upsertItem(filesRef.current, item);
        setFiles(filesRef.current);
        return;
      }
      const doc = await openText(openedNow.vaultKey, openedNow.vaultId, item).catch(
        () => EMPTY_DOCUMENT,
      );
      const saver = saverFor(openedNow, item);
      setBlocks((prev) => {
        const old = prev.find((b) => b.id === item.id);
        if (!old)
          return [
            ...prev,
            { id: item.id, rev: item.rev, initialDoc: doc, remote: { doc, version: 0 } },
          ];
        if (saver.busy || old.rev >= item.rev) return prev;
        saver.rev = item.rev;
        return prev.map((b) =>
          b.id === item.id
            ? { ...b, rev: item.rev, remote: { doc, version: b.remote.version + 1 } }
            : b,
        );
      });
    },
    [id, saverFor],
  );

  const onEvent = useCallback(
    (event: VaultStreamEvent) => {
      enqueue(async () => {
        if (event.type === "vault.gone") {
          gone();
          return;
        }
        if (event.share) {
          // Owner-only share events: counters, without moving seq.
          const counters = event.share;
          const current = vaultRef.current;
          if (current && counters.pwEpoch !== current.pwEpoch) {
            await reload();
            return;
          }
          if (current) {
            const next: VaultDetail = {
              ...current,
              viewers: counters.viewers,
              failedTotal: counters.failedTotal,
              failedAck: counters.failedAck,
              failedOnEpoch: counters.failedOnEpoch,
              rotationPending: counters.rotationPending,
              autoRotatedAt: counters.autoRotatedAt ?? null,
            };
            vaultRef.current = next;
            setVault(next);
          }
          return;
        }
        if (event.type === "file.progress") {
          // Upload progress (another tab or device): counters only, seq does not move.
          const progress = event.progress;
          if (!progress || !event.itemId) return;
          filesRef.current = filesRef.current.map((f) =>
            f.id === event.itemId ? { ...f, chunksReceived: progress.received } : f,
          );
          setFiles(filesRef.current);
          return;
        }
        if (event.type === "hello" || event.type === "sync") {
          if (event.seq !== lastSeq.current) await reload();
          return;
        }
        if (event.seq <= lastSeq.current) return;
        if (event.seq !== lastSeq.current + 1) {
          await reload();
          return;
        }
        if (event.type === "item.upserted" && event.itemId) {
          lastSeq.current = event.seq;
          await applyUpsert(event.itemId).catch(() => reload());
        } else if (event.type === "item.deleted" && event.itemId) {
          lastSeq.current = event.seq;
          const itemId = event.itemId;
          savers.current.get(itemId)?.dispose();
          savers.current.delete(itemId);
          setBlocks((prev) => prev.filter((b) => b.id !== itemId));
          filesRef.current = filesRef.current.filter((f) => f.id !== itemId);
          setFiles(filesRef.current);
        } else {
          await reload();
        }
      });
    },
    [enqueue, gone, reload, applyUpsert],
  );

  useEffect(() => {
    enqueue(reload);
  }, [enqueue, reload]);

  useVaultStream(status === "gone" ? null : id, onEvent);

  // Unsaved typing is flushed when the tab is hidden or closed, and when leaving the page.
  useEffect(() => {
    const all = savers.current;
    const flushAll = () => all.forEach((saver) => void saver.flush(true));
    const onVisibility = () => {
      if (document.visibilityState === "hidden") flushAll();
    };
    document.addEventListener("visibilitychange", onVisibility);
    window.addEventListener("pagehide", flushAll);
    return () => {
      document.removeEventListener("visibilitychange", onVisibility);
      window.removeEventListener("pagehide", flushAll);
      flushAll();
    };
  }, []);

  /**
   * One click, no confirmation (plan section 6.2): a new password, re-wrapping the same vault key.
   * Also run by itself when the server reports 20 failures on the password (rotation_pending).
   */
  const rotate = useCallback(async () => {
    const current = vaultRef.current;
    const openedNow = openedRef.current;
    if (!current || !openedNow || rotatingRef.current) return;
    rotatingRef.current = true;
    setRotating(true);
    setError("");
    try {
      const { vault: updated, password } = await rotateSharePassword(current, openedNow);
      const next = { ...openedNow, password };
      openedRef.current = next;
      vaultRef.current = { ...updated, viewers: 0 };
      setOpened(next);
      setVault(vaultRef.current);
      noteSeqRef.current(updated.seq);
      setNotice(strings.vault.rotated);
    } catch (e) {
      if (e instanceof ApiError && e.code === "ROTATION_CONFLICT") enqueue(reload);
      else setError(failureMessage(e));
    } finally {
      rotatingRef.current = false;
      setRotating(false);
    }
  }, [enqueue, reload]);

  const pending = vault?.rotationPending ?? false;
  useEffect(() => {
    if (pending && status === "ready") enqueue(rotate);
  }, [pending, status, enqueue, rotate]);

  const onAck = async (kind: "attempts" | "autoRotation") => {
    setError("");
    try {
      const { vault: updated } = await ackVault(id, kind);
      const current = vaultRef.current;
      if (!current) return;
      const next = {
        ...current,
        failedAck: updated.failedAck,
        failedTotal: updated.failedTotal,
        autoRotatedAt: updated.autoRotatedAt,
      };
      vaultRef.current = next;
      setVault(next);
    } catch (e) {
      setError(failureMessage(e));
    }
  };

  const saveName = useCallback(
    async (value: string) => {
      const current = vaultRef.current;
      const openedNow = openedRef.current;
      if (!current || !openedNow) return;
      try {
        const updated = await renameVault(current, openedNow.vaultKey, value);
        vaultRef.current = updated;
        setVault(updated);
        noteSeq(updated.seq);
      } catch (e) {
        setError(failureMessage(e));
      } finally {
        nameDirty.current = false;
      }
    },
    [noteSeq],
  );

  const onNameChange = (value: string) => {
    setName(value);
    nameDirty.current = true;
    if (nameTimer.current !== null) window.clearTimeout(nameTimer.current);
    nameTimer.current = window.setTimeout(() => void saveName(value), 400);
  };

  const onExpiry = async (choice: string) => {
    const current = vaultRef.current;
    if (!current || !choice) return;
    const at =
      choice === "max"
        ? new Date(current.maxExpiresAt)
        : new Date(Date.now() + Number(choice) * HOUR);
    setError("");
    try {
      const updated = await changeExpiry(current, at);
      vaultRef.current = updated;
      setVault(updated);
      noteSeq(updated.seq);
      setNotice(strings.vault.expiryChanged);
    } catch (e) {
      setError(failureMessage(e));
    }
  };

  const onAddText = async () => {
    const openedNow = openedRef.current;
    if (!openedNow) return;
    setError("");
    setBusy(true);
    try {
      const { item, seq } = await createTextItem(
        id,
        openedNow.vaultKey,
        openedNow.vaultId,
        EMPTY_DOCUMENT,
      );
      saverFor(openedNow, item);
      setBlocks((prev) =>
        prev.some((b) => b.id === item.id)
          ? prev
          : [
              ...prev,
              {
                id: item.id,
                rev: item.rev,
                initialDoc: EMPTY_DOCUMENT,
                remote: { doc: EMPTY_DOCUMENT, version: 0 },
              },
            ],
      );
      noteSeq(seq);
    } catch (e) {
      setError(failureMessage(e));
    } finally {
      setBusy(false);
    }
  };

  const onRemove = async (itemId: string) => {
    setError("");
    savers.current.get(itemId)?.dispose();
    try {
      const { seq } = await deleteItem(id, itemId);
      savers.current.delete(itemId);
      setBlocks((prev) => prev.filter((b) => b.id !== itemId));
      noteSeq(seq);
    } catch (e) {
      setError(failureMessage(e));
      enqueue(reload);
    }
  };

  const onMove = async (index: number, delta: -1 | 1) => {
    const order = blocks.map((b) => b.id);
    const target = index + delta;
    if (target < 0 || target >= order.length) return;
    [order[index], order[target]] = [order[target], order[index]];
    setBlocks((prev) => order.map((itemId) => prev.find((b) => b.id === itemId) as Block));
    try {
      // The order lists every item: the text blocks as moved, then the files as they are.
      const { seq } = await reorderItems(id, [...order, ...filesRef.current.map((f) => f.id)]);
      noteSeq(seq);
    } catch (e) {
      setError(failureMessage(e));
      enqueue(reload);
    }
  };

  const onFileItem = useCallback(
    (item: VaultItem, seq: number) => {
      filesRef.current = upsertItem(filesRef.current, item);
      setFiles(filesRef.current);
      noteSeq(seq);
    },
    [noteSeq],
  );

  const onFileRemoved = useCallback(
    (itemId: string, seq: number) => {
      filesRef.current = filesRef.current.filter((f) => f.id !== itemId);
      setFiles(filesRef.current);
      noteSeq(seq);
    },
    [noteSeq],
  );

  const onDelete = async () => {
    setBusy(true);
    try {
      savers.current.forEach((saver) => saver.dispose());
      await deleteVault(id);
      navigate("/");
    } catch (e) {
      setBusy(false);
      setConfirmDelete(false);
      setError(failureMessage(e));
    }
  };

  const states = Object.values(saveStates);
  const saveText = states.includes("error")
    ? strings.vault.saveFailed
    : states.some((s) => s === "pending" || s === "saving")
      ? strings.vault.saving
      : savedOnce
        ? strings.vault.saved
        : "";

  const header = <AppHeader account={account} onSignOut={onSignOut} />;
  const back = (
    <Link
      to="/"
      aria-label={strings.vault.backLabel}
      className="text-sm text-stone-600 dark:text-stone-300"
    >
      {strings.vault.back}
    </Link>
  );

  if (status === "gone") {
    return (
      <>
        {header}
        <main className="mx-auto max-w-5xl px-5 pt-6 pb-16">
          {back}
          <h1 className="mt-4 text-xl font-semibold">{strings.vault.unavailable}</h1>
          <p className="mt-1 text-sm text-stone-600 dark:text-stone-300">
            {strings.vault.unavailableHint}
          </p>
        </main>
      </>
    );
  }
  if (status === "loading" || !vault || !opened) {
    return (
      <>
        {header}
        <main className="mx-auto max-w-5xl px-5 pt-6 pb-16">
          {back}
          <p className="mt-4 text-sm text-stone-600 dark:text-stone-300" role="status">
            {strings.vault.loading}
          </p>
          {error && <FormError message={error} />}
        </main>
      </>
    );
  }

  const expiresAt = Date.parse(vault.expiresAt);
  const maxAt = Date.parse(vault.maxExpiresAt);
  const choices = DURATIONS.filter((h) => now + h * HOUR < maxAt - 60_000);
  const shareLink = buildShareLink(window.location.origin, opened.vaultId);

  return (
    <>
      {header}
      <main className="mx-auto max-w-5xl px-5 pt-6 pb-16">
        <div className="flex items-center justify-between gap-3">
          {back}
          <p
            role="status"
            className="text-sm text-stone-600 dark:text-stone-300"
            data-testid="save-state"
          >
            {saveText}
          </p>
        </div>
        <h1 className="sr-only">{name}</h1>
        <input
          aria-label={strings.vault.name}
          value={name}
          maxLength={200}
          onChange={(event) => onNameChange(event.target.value)}
          onBlur={() => {
            if (nameTimer.current !== null && nameDirty.current) {
              window.clearTimeout(nameTimer.current);
              void saveName(name);
            }
          }}
          className="-ml-1.5 mt-2 w-full rounded-md border border-transparent bg-transparent px-1.5 py-0.5 text-xl font-bold tracking-tight hover:border-stone-200 hover:bg-white focus:border-stone-300 focus:bg-white focus-visible:outline-2 focus-visible:outline-teal-700 dark:hover:border-stone-700 dark:hover:bg-stone-900 dark:focus:bg-stone-900"
        />
        <div className="mt-2 min-h-5">
          {error && <FormError message={error} />}
          <p className="sr-only" role="status">
            {notice}
          </p>
        </div>
        {(vault.autoRotatedAt || vault.failedTotal - vault.failedAck > WARNING_THRESHOLD) && (
          <div aria-label={strings.vault.banners} role="region" className="mt-2 grid gap-2">
            {vault.autoRotatedAt && (
              <div
                data-testid="auto-rotated-banner"
                className="flex flex-wrap items-center gap-2 rounded-xl border border-amber-300 bg-amber-50 px-4 py-2.5 text-sm text-amber-950 dark:border-amber-700 dark:bg-amber-950 dark:text-amber-100"
              >
                <p className="min-w-0 flex-1">
                  <strong>{strings.vault.autoRotated}</strong>
                  {strings.vault.autoRotatedHint}
                </p>
                <Button
                  className="min-h-7 px-2 py-0.5 text-sm"
                  onClick={() => void onAck("autoRotation")}
                >
                  {strings.vault.autoRotatedOk}
                </Button>
              </div>
            )}
            {vault.failedTotal - vault.failedAck > WARNING_THRESHOLD && (
              <div
                data-testid="attempts-banner"
                className="flex flex-wrap items-center gap-2 rounded-xl border border-amber-300 bg-amber-50 px-4 py-2.5 text-sm text-amber-950 dark:border-amber-700 dark:bg-amber-950 dark:text-amber-100"
              >
                <p className="min-w-0 flex-1">
                  <strong>{strings.vault.warning(vault.failedTotal)}</strong>
                  {strings.vault.warningHint}
                </p>
                <Button
                  className="min-h-7 px-2 py-0.5 text-sm"
                  disabled={rotating}
                  onClick={() => enqueue(rotate)}
                >
                  {strings.vault.changePassword}
                </Button>
                <Button
                  variant="ghost"
                  className="min-h-7 px-2 py-0.5 text-sm"
                  onClick={() => void onAck("attempts")}
                >
                  {strings.vault.dismiss}
                </Button>
              </div>
            )}
          </div>
        )}
        <div className="mt-2 grid items-start gap-5 md:grid-cols-[minmax(0,1fr)_300px]">
          <div aria-label={strings.vault.blocksLabel} role="group">
            {blocks.length === 0 && (
              <p className="mb-3 rounded-xl border border-dashed border-stone-300 px-4 py-8 text-center text-sm text-stone-600 dark:border-stone-700 dark:text-stone-300">
                {strings.vault.noBlocks}
              </p>
            )}
            {blocks.map((block, index) => (
              <TextBlock
                key={block.id}
                index={index}
                total={blocks.length}
                initialDoc={block.initialDoc}
                remote={block.remote}
                onChange={(doc) => savers.current.get(block.id)?.change(doc)}
                onRemove={() => void onRemove(block.id)}
                onMove={(delta) => void onMove(index, delta)}
              />
            ))}
            <FilesBlock
              serverVaultId={id}
              vaultKey={opened.vaultKey}
              vaultId={opened.vaultId}
              items={files}
              fileLimit={vault.fileBytesLimit}
              onItem={onFileItem}
              onRemoved={onFileRemoved}
            />
            <div className="flex gap-2">
              <Button onClick={() => void onAddText()} disabled={busy}>
                {strings.vault.addText}
              </Button>
            </div>
          </div>

          <aside aria-label={strings.vault.side} className="max-md:order-first">
            <div className="rounded-xl border border-stone-200 bg-white p-4 dark:border-stone-800 dark:bg-stone-900">
              <div className="mb-3.5">
                <ShareLink
                  link={shareLink}
                  onCopied={() => setNotice(strings.vault.copied(strings.vault.link))}
                />
                <p className="mt-1.5 text-sm text-stone-600 dark:text-stone-300">
                  {strings.vault.linkHint}{" "}
                  <a
                    href={shareLink}
                    target="_blank"
                    rel="noopener noreferrer"
                    className="text-teal-800 underline underline-offset-2 dark:text-teal-300"
                  >
                    {strings.vault.openAsViewer}
                  </a>
                </p>
              </div>
              <div className="mb-3.5">
                <p className="text-xs font-semibold tracking-wide text-stone-600 uppercase dark:text-stone-300">
                  {strings.vault.password}
                </p>
                <div className="mt-0.5 flex items-center justify-between gap-2">
                  <span
                    data-testid="share-password"
                    className="font-mono text-2xl font-bold tracking-[0.18em]"
                  >
                    {opened.password}
                  </span>
                  <span className="flex gap-1.5">
                    <Button
                      className="min-h-7 px-2 py-0.5 text-sm"
                      aria-label={strings.vault.copyPassword}
                      onClick={() => {
                        void navigator.clipboard?.writeText(opened.password).catch(() => undefined);
                        setNotice(strings.vault.copied(strings.vault.password));
                      }}
                    >
                      {strings.vault.copy}
                    </Button>
                    <Button
                      className="min-h-7 px-2 py-0.5 text-sm"
                      title={strings.vault.rotateTitle}
                      disabled={rotating}
                      onClick={() => enqueue(rotate)}
                    >
                      {strings.vault.rotate}
                    </Button>
                  </span>
                </div>
                <p className="mt-1.5 text-sm text-stone-600 dark:text-stone-300">
                  {strings.vault.passwordHint}
                </p>
              </div>
              <div>
                <label
                  htmlFor={expiryId}
                  className="text-xs font-semibold tracking-wide text-stone-600 uppercase dark:text-stone-300"
                >
                  {strings.vault.changeExpiry}
                </label>
                <select
                  id={expiryId}
                  value=""
                  onChange={(event) => void onExpiry(event.target.value)}
                  className="mt-1 min-h-9 w-full rounded-lg border border-stone-300 bg-white px-2.5 py-1.5 dark:border-stone-600 dark:bg-stone-900"
                >
                  <option value="">{strings.vault.expiryChoose}</option>
                  {choices.map((h) => (
                    <option key={h} value={String(h)}>
                      {strings.vault.expiryIn(strings.vault.durations[h])}
                    </option>
                  ))}
                  <option value="max">
                    {strings.vault.expiryLatest(formatWhen(new Date(maxAt)))}
                  </option>
                </select>
                <p
                  className="mt-1.5 text-sm text-stone-600 dark:text-stone-300"
                  data-testid="expires-in"
                >
                  {strings.vault.deletedIn(formatTimeLeft(expiresAt - now))}
                </p>
              </div>
            </div>
            <div className="mt-3 rounded-xl border border-stone-200 bg-white p-4 text-sm dark:border-stone-800 dark:bg-stone-900">
              <div className="flex justify-between py-1">
                <span className="text-stone-600 dark:text-stone-300">
                  {strings.vault.viewingNow}
                </span>
                <span data-testid="viewing-now" className="flex items-center gap-1.5">
                  {vault.viewers > 0 && (
                    <span
                      aria-hidden="true"
                      className="inline-block size-2 rounded-full bg-green-700 motion-safe:animate-pulse dark:bg-green-400"
                    />
                  )}
                  {vault.viewers}
                </span>
              </div>
              <div className="flex justify-between py-1">
                <span className="text-stone-600 dark:text-stone-300">
                  {strings.vault.failedAttempts}
                </span>
                <span data-testid="failed-total">{vault.failedTotal}</span>
              </div>
              <div className="flex justify-between py-1">
                <span className="text-stone-600 dark:text-stone-300">
                  {strings.vault.onThisPassword}
                </span>
                <span data-testid="failed-on-password">{vault.failedOnEpoch} / 20</span>
              </div>
            </div>
            <Button
              variant="ghost"
              wide
              className="mt-3 text-red-700 dark:text-red-400"
              onClick={() => setConfirmDelete(true)}
            >
              {strings.vault.delete}
            </Button>
          </aside>
        </div>
        <ConfirmDialog
          open={confirmDelete}
          title={strings.vault.confirmDelete.title}
          body={strings.vault.confirmDelete.body}
          action={strings.vault.confirmDelete.action}
          busy={busy}
          onConfirm={() => void onDelete()}
          onCancel={() => setConfirmDelete(false)}
        />
      </main>
    </>
  );
}
