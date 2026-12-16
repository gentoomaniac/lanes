import DOMPurify from "dompurify";
import { replaceDeletedImage } from "../deletedFiles";
import { markdownSanitizer } from "./markdownSanitizer";
import { renderMarkdown } from "./renderMarkdown";

const sanitize = markdownSanitizer(DOMPurify);

interface MarkdownProps {
  source: string;
  /** Changes the sanitized document before it is shown, e.g. to turn references into chips. */
  decorate?: (root: HTMLElement) => void;
}

export function Markdown({ source, decorate }: MarkdownProps) {
  const root = document.createElement("div");
  root.append(sanitize(renderMarkdown(source)));
  decorate?.(root);
  return <div className="markdown" onErrorCapture={(event) => void replaceDeletedImage(event)} dangerouslySetInnerHTML={{ __html: root.innerHTML }} />;
}
