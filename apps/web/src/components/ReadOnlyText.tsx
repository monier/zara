import { EditorContent, useEditor } from "@tiptap/react";
import { useEffect } from "react";
import { parseDoc, richTextKit } from "./richText";

/**
 * A rich-text block for the viewer: a read-only Tiptap instance on the same schema as the owner's
 * editor, so the document is schema-validated and never injected as HTML. No toolbar, no editing.
 */
export function ReadOnlyText({ doc, label }: { doc: string; label: string }) {
  const editor = useEditor({
    extensions: [richTextKit()],
    content: parseDoc(doc),
    injectCSS: false,
    enableContentCheck: true,
    editable: false,
    editorProps: {
      attributes: {
        "aria-label": label,
        role: "document",
        class: "zara-rt px-4 py-3.5 outline-none",
      },
    },
  });

  useEffect(() => {
    const content = parseDoc(doc);
    if (editor && content) editor.commands.setContent(content, { emitUpdate: false });
  }, [doc, editor]);

  return <EditorContent editor={editor} />;
}
