import { EditorContent, useEditor, useEditorState, type Editor } from "@tiptap/react";
import StarterKit from "@tiptap/starter-kit";
import { Placeholder } from "@tiptap/extensions/placeholder";
import { useEffect, useId, useRef, useState, type ReactNode } from "react";
import { strings } from "../strings";
import { Button } from "./Button";

/** Rich-text links: http, https and mailto only (plan section 11). */
export const ALLOWED_LINK = /^(https?:\/\/|mailto:)/i;

interface TextBlockProps {
  index: number;
  total: number;
  /** The document this block opened with (Tiptap JSON). */
  initialDoc: string;
  /** A newer document from elsewhere (another tab or device); applied when `version` changes. */
  remote: { doc: string; version: number };
  onChange: (doc: string) => void;
  onRemove: () => void;
  onMove: (delta: -1 | 1) => void;
  disabled?: boolean;
}

function parseDoc(doc: string): object | null {
  try {
    return JSON.parse(doc) as object;
  } catch {
    return null;
  }
}

function ToolButton({
  label,
  active,
  onClick,
  children,
}: {
  label: string;
  active?: boolean;
  onClick: () => void;
  children: ReactNode;
}) {
  return (
    <button
      type="button"
      aria-label={label}
      title={label}
      aria-pressed={active === undefined ? undefined : active}
      // A mouse press must not move focus out of the editor (its selection and stored marks stay);
      // with the keyboard, the command itself moves focus back into the text.
      onMouseDown={(event) => event.preventDefault()}
      onClick={onClick}
      className={`h-[30px] min-w-[30px] rounded-md px-1.5 text-stone-700 hover:bg-stone-100 hover:text-stone-900 focus-visible:outline-2 focus-visible:outline-offset-1 focus-visible:outline-teal-700 dark:text-stone-300 dark:hover:bg-stone-800 dark:hover:text-stone-100 dark:focus-visible:outline-teal-400 ${active ? "bg-stone-200 text-stone-900 dark:bg-stone-700 dark:text-stone-100" : ""}`}
    >
      {children}
    </button>
  );
}

function Toolbar({ editor, onLink }: { editor: Editor; onLink: () => void }) {
  const state = useEditorState({
    editor,
    selector: ({ editor: e }) => ({
      bold: e.isActive("bold"),
      italic: e.isActive("italic"),
      underline: e.isActive("underline"),
      heading: e.isActive("heading", { level: 2 }),
      bulletList: e.isActive("bulletList"),
      orderedList: e.isActive("orderedList"),
      code: e.isActive("codeBlock"),
      link: e.isActive("link"),
    }),
  });
  const t = strings.vault.tools;
  const chain = () => editor.chain().focus();
  return (
    <div role="toolbar" aria-label={strings.vault.toolbar} className="flex flex-wrap gap-0.5">
      <ToolButton label={t.bold} active={state.bold} onClick={() => chain().toggleBold().run()}>
        <b>B</b>
      </ToolButton>
      <ToolButton
        label={t.italic}
        active={state.italic}
        onClick={() => chain().toggleItalic().run()}
      >
        <i>I</i>
      </ToolButton>
      <ToolButton
        label={t.underline}
        active={state.underline}
        onClick={() => chain().toggleUnderline().run()}
      >
        <u>U</u>
      </ToolButton>
      <ToolButton
        label={t.heading}
        active={state.heading}
        onClick={() => chain().toggleHeading({ level: 2 }).run()}
      >
        H
      </ToolButton>
      <ToolButton
        label={t.bulletList}
        active={state.bulletList}
        onClick={() => chain().toggleBulletList().run()}
      >
        • ≡
      </ToolButton>
      <ToolButton
        label={t.orderedList}
        active={state.orderedList}
        onClick={() => chain().toggleOrderedList().run()}
      >
        1. ≡
      </ToolButton>
      <ToolButton
        label={t.code}
        active={state.code}
        onClick={() => chain().toggleCodeBlock().run()}
      >
        {"</>"}
      </ToolButton>
      <ToolButton label={t.link} active={state.link} onClick={onLink}>
        🔗
      </ToolButton>
    </div>
  );
}

/**
 * One rich-text block of the owner's vault page: the Tiptap editor (StarterKit with underline and
 * link) and its toolbar, plus remove and move controls. Content is a schema-validated Tiptap
 * document — never raw HTML. Tiptap's CSS injection is off (the CSP forbids inline styles); the
 * styles live in index.css.
 */
export function TextBlock({
  index,
  total,
  initialDoc,
  remote,
  onChange,
  onRemove,
  onMove,
  disabled = false,
}: TextBlockProps) {
  const onChangeRef = useRef(onChange);
  useEffect(() => {
    onChangeRef.current = onChange;
  }, [onChange]);
  const label = strings.vault.textBlock(index + 1);
  const linkInputId = useId();
  const [linkOpen, setLinkOpen] = useState(false);
  const [linkValue, setLinkValue] = useState("");
  const [linkError, setLinkError] = useState("");

  const editor = useEditor({
    extensions: [
      StarterKit.configure({
        heading: { levels: [2] },
        blockquote: false,
        strike: false,
        horizontalRule: false,
        link: {
          openOnClick: false,
          autolink: true,
          defaultProtocol: "https",
          protocols: ["mailto"],
          HTMLAttributes: { rel: "noopener noreferrer nofollow", target: "_blank" },
          isAllowedUri: (url) => ALLOWED_LINK.test(url),
          shouldAutoLink: (url) => ALLOWED_LINK.test(url),
        },
      }),
      Placeholder.configure({ placeholder: strings.vault.placeholder }),
    ],
    content: parseDoc(initialDoc),
    injectCSS: false,
    enableContentCheck: true,
    editable: !disabled,
    editorProps: {
      attributes: {
        "aria-label": label,
        "aria-multiline": "true",
        role: "textbox",
        class: "zara-rt min-h-[110px] px-4 py-3.5 outline-none",
      },
    },
    onUpdate: ({ editor: e }) => onChangeRef.current(JSON.stringify(e.getJSON())),
  });

  // A newer document from elsewhere replaces the content, without echoing it back as a change.
  const appliedVersion = useRef(remote.version);
  useEffect(() => {
    if (remote.version === appliedVersion.current) return;
    appliedVersion.current = remote.version;
    const doc = parseDoc(remote.doc);
    if (doc && editor) {
      const { from, to } = editor.state.selection;
      editor.commands.setContent(doc, { emitUpdate: false });
      const size = editor.state.doc.content.size;
      editor.commands.setTextSelection({ from: Math.min(from, size), to: Math.min(to, size) });
    }
  }, [remote, editor]);

  const openLink = () => {
    if (!editor) return;
    setLinkValue((editor.getAttributes("link").href as string | undefined) ?? "https://");
    setLinkError("");
    setLinkOpen(true);
  };
  const applyLink = () => {
    if (!editor) return;
    const href = linkValue.trim();
    if (!ALLOWED_LINK.test(href)) {
      setLinkError(strings.vault.linkInvalid);
      return;
    }
    editor.chain().focus().extendMarkRange("link").setLink({ href }).run();
    setLinkOpen(false);
  };
  const removeLink = () => {
    editor?.chain().focus().extendMarkRange("link").unsetLink().run();
    setLinkOpen(false);
  };

  return (
    <section
      aria-label={label}
      data-testid="text-block"
      className="mb-3 overflow-hidden rounded-xl border border-stone-200 bg-white dark:border-stone-800 dark:bg-stone-900"
    >
      <div className="flex flex-wrap items-center justify-between gap-1 border-b border-stone-200 py-1.5 pr-2 pl-3 dark:border-stone-800">
        {editor && <Toolbar editor={editor} onLink={openLink} />}
        <div className="flex gap-0.5">
          <Button
            variant="ghost"
            className="min-h-7 px-2 py-0.5 text-sm"
            aria-label={strings.vault.moveUpLabel(index + 1)}
            disabled={disabled || index === 0}
            onClick={() => onMove(-1)}
          >
            {strings.vault.moveUp}
          </Button>
          <Button
            variant="ghost"
            className="min-h-7 px-2 py-0.5 text-sm"
            aria-label={strings.vault.moveDownLabel(index + 1)}
            disabled={disabled || index === total - 1}
            onClick={() => onMove(1)}
          >
            {strings.vault.moveDown}
          </Button>
          <Button
            variant="ghost"
            className="min-h-7 px-2 py-0.5 text-sm"
            aria-label={strings.vault.removeLabel(index + 1)}
            disabled={disabled}
            onClick={onRemove}
          >
            {strings.vault.remove}
          </Button>
        </div>
      </div>
      {linkOpen && (
        <form
          className="flex flex-wrap items-center gap-2 border-b border-stone-200 px-3 py-2 dark:border-stone-800"
          onSubmit={(event) => {
            event.preventDefault();
            applyLink();
          }}
          onKeyDown={(event) => {
            if (event.key === "Escape") {
              setLinkOpen(false);
              editor?.commands.focus();
            }
          }}
        >
          <label htmlFor={linkInputId} className="sr-only">
            {strings.vault.linkAddress}
          </label>
          <input
            id={linkInputId}
            autoFocus
            type="text"
            inputMode="url"
            value={linkValue}
            placeholder={strings.vault.linkPrompt}
            onChange={(event) => setLinkValue(event.target.value)}
            className="min-h-8 min-w-0 flex-1 rounded-lg border border-stone-300 bg-white px-2 py-1 text-sm dark:border-stone-600 dark:bg-stone-900"
          />
          <Button type="submit" className="min-h-8 py-0.5 text-sm">
            {strings.vault.linkApply}
          </Button>
          <Button
            type="button"
            variant="ghost"
            className="min-h-8 py-0.5 text-sm"
            onClick={removeLink}
          >
            {strings.vault.linkRemove}
          </Button>
          <Button
            type="button"
            variant="ghost"
            className="min-h-8 py-0.5 text-sm"
            onClick={() => setLinkOpen(false)}
          >
            {strings.vault.linkCancel}
          </Button>
          {linkError && (
            <p role="alert" className="w-full text-sm text-red-700 dark:text-red-400">
              {linkError}
            </p>
          )}
        </form>
      )}
      <EditorContent editor={editor} />
    </section>
  );
}
