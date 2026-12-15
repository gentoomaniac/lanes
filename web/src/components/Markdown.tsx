import DOMPurify from "dompurify";
import { marked } from "marked";

// Links in user content open in a new tab and cannot reach back to the app.
DOMPurify.addHook("afterSanitizeAttributes", (node) => {
  if (node.tagName === "A") {
    node.setAttribute("target", "_blank");
    node.setAttribute("rel", "noopener noreferrer");
  }
});

interface MarkdownProps {
  source: string;
  /** Changes the sanitized document before it is shown, e.g. to turn references into chips. */
  decorate?: (root: HTMLElement) => void;
}

export function Markdown({ source, decorate }: MarkdownProps) {
  const root = document.createElement("div");
  root.append(DOMPurify.sanitize(marked.parse(source, { async: false, breaks: true, gfm: true }), { RETURN_DOM_FRAGMENT: true }) ?? "");
  decorate?.(root);
  return <div className="markdown" dangerouslySetInnerHTML={{ __html: root.innerHTML }} />;
}
