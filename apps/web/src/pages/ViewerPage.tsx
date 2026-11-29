import { useCallback, useEffect, useId, useRef, useState, type FormEvent } from "react";
import { Button } from "../components/Button";
import { FormError } from "../components/FormError";
import { ReadOnlyText } from "../components/ReadOnlyText";
import { SharedFiles } from "../components/SharedFiles";
import { useEventStream, type StreamEvent } from "../hooks/useEventStream";
import { useNow } from "../hooks/useNow";
import { ApiError } from "../services/api/client";
import {
  hello,
  readShare,
  readShareItem,
  shareEventsUrl,
  type AttemptState,
  type HelloAnswer,
} from "../services/api/share";
import type { VaultItem } from "../services/api/vaults";
import {
  formatVaultId,
  normalizeSharePassword,
  parseVaultId,
  vaultIdFromFragment,
} from "../services/crypto";
import {
  forgetVaultKey,
  openSharedName,
  openSharedText,
  resolveLink,
  storedVaultKey,
  unlockVault,
  type ViewerLink,
} from "../services/viewer";
import { errorMessage, strings } from "../strings";
import { formatTimeLeft } from "../utils/time";
import { fileItems, upsertItem } from "../services/files";

type Phase = "opening" | "typing" | "gate" | "open" | "unavailable";

interface Block {
  id: string;
  rev: number;
  /** Tiptap JSON, or null when the block does not authenticate. */
  doc: string | null;
}

interface Gate {
  attemptsLeft: number;
  /** Local deadlines from the server's relative seconds (the page's clock may differ). */
  retryUntil: number;
  lockedUntil: number;
  note: string;
}

const VIEWER_EVENT_TYPES = [
  "hello",
  "sync",
  "item.upserted",
  "item.deleted",
  "items.reordered",
  "vault.updated",
  "vault.gone",
  "file.progress",
  "share.rotated",
] as const;

const FRESH_GATE: Gate = { attemptsLeft: 3, retryUntil: 0, lockedUntil: 0, note: "" };

function gateFrom(state: AttemptState, note = ""): Gate {
  const now = Date.now();
  return {
    attemptsLeft: state.attemptsLeft,
    retryUntil: state.retryAt ? now + state.retryInSeconds * 1000 : 0,
    lockedUntil: state.lockedUntil ? now + state.lockedForSeconds * 1000 : 0,
    note,
  };
}

function isApiError(error: unknown, ...codes: string[]): error is ApiError {
  return error instanceof ApiError && codes.includes(error.code);
}

async function decryptBlocks(vaultKey: CryptoKey, vaultId: string, items: VaultItem[]) {
  return Promise.all(
    items
      .filter((item) => item.type === "text")
      .map(async (item) => ({
        id: item.id,
        rev: item.rev,
        doc: await openSharedText(vaultKey, vaultId, item),
      })),
  );
}

const field =
  "mt-1 min-h-11 w-full rounded-lg border border-stone-300 bg-white px-3 py-2 text-center font-mono text-xl tracking-[0.2em] focus-visible:outline-2 focus-visible:outline-teal-700 disabled:opacity-60 dark:border-stone-600 dark:bg-stone-900 dark:focus-visible:outline-teal-400";

/**
 * The viewer app at `/v` (mockup tabs "Viewer" and "Unavailable"): its own lazy chunk, no account,
 * read-only. The vault ID comes from the URL fragment — never sent — or is typed when the address
 * has none (hyphens anywhere). The gate shows attempts left, the 30-second wait and the 24-hour
 * lock from the server's values; the open view follows the vault live; a rotation returns here.
 */
/** Where the page starts, from the address: no fragment → type the ID; a malformed one → unavailable. */
function startFromAddress(): { phase: Phase; vaultId: string | null } {
  const hash = window.location.hash;
  if (hash === "" || hash === "#") return { phase: "typing", vaultId: null };
  const vaultId = vaultIdFromFragment(hash);
  return vaultId === null ? { phase: "unavailable", vaultId } : { phase: "opening", vaultId };
}

export default function ViewerPage() {
  const [start] = useState(startFromAddress);
  const [phase, setPhase] = useState<Phase>(start.phase);
  const [typing, setTyping] = useState(start.phase === "typing");
  const [vaultLabel, setVaultLabel] = useState(start.vaultId ? formatVaultId(start.vaultId) : "");
  const [busy, setBusy] = useState(false);
  const [typedId, setTypedId] = useState("");
  const [password, setPassword] = useState("");
  const [gate, setGate] = useState<Gate>(FRESH_GATE);
  const [paused, setPaused] = useState(false);
  const [error, setError] = useState("");
  const [name, setName] = useState("");
  const [expiresAt, setExpiresAt] = useState(0);
  const [blocks, setBlocks] = useState<Block[]>([]);
  const [files, setFiles] = useState<VaultItem[]>([]);
  const [openKey, setOpenKey] = useState<{ key: CryptoKey; vaultId: string } | null>(null);
  const [linkTag, setLinkTag] = useState<string | null>(null);
  const now = useNow(1000);
  const idField = useId();
  const pwField = useId();

  const link = useRef<ViewerLink | null>(null);
  const greeting = useRef<HelloAnswer | null>(null);
  const vaultKey = useRef<CryptoKey | null>(null);
  const lastSeq = useRef(0);
  const queue = useRef<Promise<void>>(Promise.resolve());
  const passwordInput = useRef<HTMLInputElement>(null);

  const enqueue = useCallback((task: () => Promise<void>) => {
    queue.current = queue.current.then(task).catch(() => undefined);
  }, []);

  /** Back to the gate (a rotation, an expired or refused session) with fresh share values. */
  const toGate = useCallback(async (note: string) => {
    const current = link.current;
    vaultKey.current = null;
    setLinkTag(null);
    if (!current) return;
    await forgetVaultKey(current);
    try {
      const answer = await hello(current.tag);
      greeting.current = answer;
      setPaused(answer.paused);
      setGate(gateFrom(answer, note));
    } catch (e) {
      if (e instanceof ApiError && e.status === 404) {
        setPhase("unavailable");
        return;
      }
      setGate({ ...FRESH_GATE, note });
    }
    setPassword("");
    setPhase("gate");
  }, []);

  /** Reads and decrypts the whole vault; false when the server refused the session. */
  const load = useCallback(async (): Promise<boolean> => {
    const current = link.current;
    const key = vaultKey.current;
    if (!current || !key) return false;
    try {
      const { vault } = await readShare(current.tag);
      const [title, docs] = await Promise.all([
        openSharedName(key, vault.encName),
        decryptBlocks(key, current.vaultId, vault.items),
      ]);
      lastSeq.current = vault.seq;
      setName(title);
      setExpiresAt(Date.parse(vault.expiresAt));
      setBlocks(docs);
      setFiles(fileItems(vault.items));
      setOpenKey({ key, vaultId: current.vaultId });
      setPhase("open");
      setLinkTag(current.tag);
      return true;
    } catch (e) {
      if (e instanceof ApiError && e.status === 404) {
        setPhase("unavailable");
        return true;
      }
      if (e instanceof ApiError && e.status === 401) return false;
      throw e;
    }
  }, []);

  const reload = useCallback(async () => {
    if (!(await load())) await toGate(strings.viewer.rotated);
  }, [load, toGate]);

  /** Resolves a vault ID: tag and link secret (Argon2id), hello, then the stored key if any. */
  const resolve = useCallback(
    async (vaultId: string, fromTyping: boolean): Promise<boolean> => {
      const resolved = await resolveLink(vaultId);
      let answer: HelloAnswer;
      try {
        answer = await hello(resolved.tag);
      } catch (e) {
        if (e instanceof ApiError && e.status === 404) {
          if (fromTyping) setError(strings.viewer.typedUnavailable);
          else setPhase("unavailable");
          return false;
        }
        throw e;
      }
      link.current = resolved;
      greeting.current = answer;
      setPaused(answer.paused);
      setGate(gateFrom(answer));
      if (fromTyping) {
        // The address now carries the ID (in the fragment, which is never sent): a reload reopens.
        window.history.replaceState(null, "", `/v#${formatVaultId(vaultId)}`);
        setVaultLabel(formatVaultId(vaultId));
        setTyping(false);
      }
      const stored = await storedVaultKey(resolved);
      if (stored) {
        vaultKey.current = stored;
        if (await load()) return false;
        vaultKey.current = null;
        await forgetVaultKey(resolved);
      }
      return true;
    },
    [load],
  );

  useEffect(() => {
    const vaultId = start.vaultId;
    if (start.phase !== "opening" || vaultId === null) return;
    enqueue(async () => {
      try {
        if (await resolve(vaultId, false)) setPhase("gate");
      } catch (e) {
        setError(errorMessage(e instanceof ApiError ? e.code : "NETWORK_ERROR"));
        setPhase("gate");
      }
    });
  }, [enqueue, resolve, start]);

  // Another link pasted into the address bar changes only the fragment: start over with it.
  useEffect(() => {
    const onHashChange = () => window.location.reload();
    window.addEventListener("hashchange", onHashChange);
    return () => window.removeEventListener("hashchange", onHashChange);
  }, []);

  const tryPassword = async (typed: string) => {
    const current = link.current;
    if (!current || !greeting.current) return;
    const pw = normalizeSharePassword(typed);
    if (pw === null) {
      setError(strings.viewer.passwordShape);
      return;
    }
    // Fresh share values first: the password may have been rotated while the gate was open.
    let answer: HelloAnswer;
    try {
      answer = await hello(current.tag);
    } catch (e) {
      if (e instanceof ApiError && e.status === 404) setPhase("unavailable");
      else setError(errorMessage(e instanceof ApiError ? e.code : "NETWORK_ERROR"));
      return;
    }
    greeting.current = answer;
    setPaused(answer.paused);
    if (answer.paused) {
      setGate(gateFrom(answer, strings.viewer.paused));
      return;
    }
    try {
      vaultKey.current = await unlockVault(current, pw, answer);
      setPassword("");
      if (!(await load())) await toGate("");
    } catch (e) {
      vaultKey.current = null;
      if (isApiError(e, "WRONG_PASSWORD", "SHARE_WAIT", "SHARE_LOCKED")) {
        setGate(gateFrom(e.data as AttemptState));
        setPassword("");
      } else if (isApiError(e, "SHARE_PAUSED")) {
        setPaused(true);
        setGate((g) => ({ ...g, note: strings.viewer.paused }));
      } else if (e instanceof ApiError && e.status === 404) {
        setPhase("unavailable");
      } else {
        setError(errorMessage(e instanceof ApiError ? e.code : "INTERNAL_SERVER_ERROR"));
      }
    }
  };

  const onSubmit = (event: FormEvent) => {
    event.preventDefault();
    if (busy) return;
    setError("");
    setBusy(true);
    enqueue(async () => {
      try {
        if (typing) {
          const vaultId = parseVaultId(typedId.trim());
          if (vaultId === null) {
            setError(strings.viewer.typedUnavailable);
            return;
          }
          if (!(await resolve(vaultId, true))) return;
          setPhase("gate");
        }
        await tryPassword(password);
      } catch (e) {
        setError(errorMessage(e instanceof ApiError ? e.code : "NETWORK_ERROR"));
      } finally {
        setBusy(false);
      }
    });
  };

  const onEvent = useCallback(
    (event: StreamEvent) => {
      enqueue(async () => {
        if (event.type === "vault.gone") {
          setLinkTag(null);
          setPhase("unavailable");
          return;
        }
        if (event.type === "share.rotated") {
          await toGate(strings.viewer.rotated);
          return;
        }
        if (event.type === "file.progress") {
          // Chunks arriving: counters only, seq does not move.
          const progress = event.progress;
          if (!progress || !event.itemId) return;
          setFiles((prev) =>
            prev.map((f) =>
              f.id === event.itemId ? { ...f, chunksReceived: progress.received } : f,
            ),
          );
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
        const current = link.current;
        const key = vaultKey.current;
        if (event.type === "item.upserted" && event.itemId && current && key) {
          const { item } = await readShareItem(current.tag, event.itemId);
          if (item.type === "file") {
            lastSeq.current = event.seq;
            setFiles((prev) => upsertItem(prev, item));
            return;
          }
          const doc = await openSharedText(key, current.vaultId, item);
          lastSeq.current = event.seq;
          let known = false;
          setBlocks((prev) => {
            known = prev.some((b) => b.id === item.id);
            return known
              ? prev.map((b) => (b.id === item.id ? { id: item.id, rev: item.rev, doc } : b))
              : prev;
          });
          if (!known) await reload();
        } else if (event.type === "item.deleted" && event.itemId) {
          lastSeq.current = event.seq;
          const gone = event.itemId;
          setBlocks((prev) => prev.filter((b) => b.id !== gone));
          setFiles((prev) => prev.filter((f) => f.id !== gone));
        } else {
          await reload();
        }
      });
    },
    [enqueue, reload, toGate],
  );

  const onClosed = useCallback(() => enqueue(reload), [enqueue, reload]);
  useEventStream(
    phase === "open" && linkTag ? shareEventsUrl(linkTag) : null,
    VIEWER_EVENT_TYPES,
    onEvent,
    onClosed,
  );

  const locked = gate.lockedUntil > now;
  const waiting = !locked && gate.retryUntil > now;
  const blocked = locked || waiting || busy;
  useEffect(() => {
    if (phase === "gate" && !blocked) passwordInput.current?.focus({ preventScroll: true });
  }, [phase, blocked]);

  const header = (
    <header className="border-b border-stone-200 bg-white px-5 py-3 dark:border-stone-800 dark:bg-stone-900">
      <span className="text-lg font-bold tracking-tight">{strings.appName}</span>
    </header>
  );

  if (phase === "unavailable") {
    return (
      <>
        {header}
        <main className="mx-auto max-w-md px-5 pt-16 text-center">
          <h1 className="text-xl font-semibold">{strings.viewer.unavailable}</h1>
          <p className="mt-2 text-sm text-stone-600 dark:text-stone-300">
            {strings.viewer.unavailableHint}
          </p>
        </main>
      </>
    );
  }

  if (phase === "open") {
    return (
      <>
        {header}
        <main className="mx-auto max-w-3xl px-5 pt-6 pb-16">
          <div className="mb-4 flex flex-wrap items-center justify-between gap-2">
            <h1 className="text-xl font-bold tracking-tight" data-testid="viewer-name">
              {name}
            </h1>
            <p
              className="flex items-center gap-1.5 text-sm text-stone-600 dark:text-stone-300"
              data-testid="viewer-live"
            >
              <span
                aria-hidden="true"
                className="inline-block size-2 rounded-full bg-green-700 motion-safe:animate-pulse dark:bg-green-400"
              />
              {strings.viewer.live}
              {strings.viewer.expiresIn(formatTimeLeft(expiresAt - now))}
            </p>
          </div>
          <div role="group" aria-label={strings.viewer.content}>
            {blocks.length === 0 && files.length === 0 && (
              <p className="text-sm text-stone-600 dark:text-stone-300">{strings.viewer.empty}</p>
            )}
            {blocks.map((block, index) => (
              <section
                key={block.id}
                data-testid="viewer-block"
                aria-label={strings.vault.textBlock(index + 1)}
                className="mb-3 overflow-hidden rounded-xl border border-stone-200 bg-white dark:border-stone-800 dark:bg-stone-900"
              >
                {block.doc === null ? (
                  <p className="px-4 py-3.5 text-sm text-stone-600 dark:text-stone-300">
                    {strings.viewer.unreadable}
                  </p>
                ) : (
                  <ReadOnlyText doc={block.doc} label={strings.vault.textBlock(index + 1)} />
                )}
              </section>
            ))}
            {openKey && linkTag && (
              <SharedFiles
                items={files}
                vaultKey={openKey.key}
                vaultId={openKey.vaultId}
                tag={linkTag}
              />
            )}
          </div>
        </main>
      </>
    );
  }

  const message = locked
    ? strings.viewer.locked(formatTimeLeft(gate.lockedUntil - now))
    : waiting
      ? strings.viewer.wrongWait(Math.ceil((gate.retryUntil - now) / 1000), gate.attemptsLeft)
      : paused
        ? strings.viewer.paused
        : gate.note
          ? gate.note
          : gate.attemptsLeft < 3
            ? strings.viewer.attemptsLeft(gate.attemptsLeft)
            : "";

  return (
    <>
      {header}
      <main className="mx-auto max-w-sm px-5 pt-12 pb-16">
        <div className="rounded-xl border border-stone-200 bg-white p-6 dark:border-stone-800 dark:bg-stone-900">
          <h1 className="mb-3 text-center text-xl font-semibold">{strings.viewer.openTitle}</h1>
          <form onSubmit={onSubmit} noValidate>
            {typing ? (
              <div className="mb-3">
                <label htmlFor={idField} className="text-sm font-medium">
                  {strings.viewer.vaultIdField}
                </label>
                <input
                  id={idField}
                  autoFocus
                  value={typedId}
                  maxLength={12}
                  autoComplete="off"
                  spellCheck={false}
                  placeholder="xxxx-xxxx"
                  disabled={busy}
                  onChange={(event) => setTypedId(event.target.value.replace(/[^A-Za-z0-9-]/g, ""))}
                  className={field}
                />
              </div>
            ) : (
              <p className="mt-0 mb-3 text-center text-sm text-stone-600 dark:text-stone-300">
                {phase === "opening" ? (
                  strings.viewer.opening
                ) : (
                  <span className="font-mono">{strings.viewer.vaultLabel(vaultLabel)}</span>
                )}
              </p>
            )}
            <div className="mb-3">
              <label htmlFor={pwField} className="text-sm font-medium">
                {strings.viewer.passwordField}
              </label>
              <input
                id={pwField}
                ref={passwordInput}
                value={password}
                maxLength={6}
                autoComplete="off"
                autoCapitalize="characters"
                spellCheck={false}
                disabled={blocked || (phase === "opening" && !typing)}
                onChange={(event) =>
                  setPassword(event.target.value.toUpperCase().replace(/[^A-Z0-9]/g, ""))
                }
                className={field}
              />
            </div>
            <p
              role="status"
              data-testid="gate-message"
              className="mb-3 min-h-5 text-center text-sm text-red-700 dark:text-red-400"
            >
              {message}
            </p>
            {error && <FormError message={error} />}
            <Button
              type="submit"
              variant="primary"
              wide
              disabled={blocked || (phase === "opening" && !typing)}
            >
              {busy || phase === "opening" ? strings.viewer.opening : strings.viewer.open}
            </Button>
          </form>
        </div>
      </main>
    </>
  );
}
