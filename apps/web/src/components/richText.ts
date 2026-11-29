// The rich-text schema shared by the owner's editor and the viewer's read-only view: StarterKit
// with heading level 2, underline and link (http, https, mailto only — plan section 11).

import StarterKit from "@tiptap/starter-kit";

/** Rich-text links: http, https and mailto only (plan section 11). */
export const ALLOWED_LINK = /^(https?:\/\/|mailto:)/i;

/** The StarterKit configuration of every rich-text block. */
export function richTextKit() {
  return StarterKit.configure({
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
  });
}

/** A Tiptap JSON document, or null when it does not parse. */
export function parseDoc(doc: string): object | null {
  try {
    return JSON.parse(doc) as object;
  } catch {
    return null;
  }
}
