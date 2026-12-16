import DOMPurify from "dompurify";
import { marked } from "marked";
import { markdownSanitizer } from "./markdownSanitizer";

const sanitize = markdownSanitizer(DOMPurify);

interface MarkdownProps {
  source: string;
  /** Changes the sanitized document before it is shown, e.g. to turn references into chips. */
  decorate?: (root: HTMLElement) => void;
}

export function Markdown({ source, decorate }: MarkdownProps) {
  const root = document.createElement("div");
  root.append(sanitize(marked.parse(source, { async: false, breaks: true, gfm: true })));
  decorate?.(root);
  return <div className="markdown" dangerouslySetInnerHTML={{ __html: root.innerHTML }} />;
}
