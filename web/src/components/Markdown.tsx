import DOMPurify from "dompurify";
import { marked } from "marked";

// Links in user content open in a new tab and cannot reach back to the app.
DOMPurify.addHook("afterSanitizeAttributes", (node) => {
  if (node.tagName === "A") {
    node.setAttribute("target", "_blank");
    node.setAttribute("rel", "noopener noreferrer");
  }
});

export function Markdown({ source }: { source: string }) {
  const html = DOMPurify.sanitize(marked.parse(source, { async: false, breaks: true, gfm: true }));
  return <div className="markdown" dangerouslySetInnerHTML={{ __html: html }} />;
}
