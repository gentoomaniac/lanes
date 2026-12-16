import DOMPurify from "dompurify";
import { useRef, type MouseEvent } from "react";
import { replaceDeletedImage } from "../deletedFiles";
import { markdownSanitizer } from "./markdownSanitizer";
import { imagesOfText } from "./lightboxNav";
import { useLightbox } from "./Lightbox";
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
  const container = useRef<HTMLDivElement>(null);
  const openImages = useLightbox();
  // A click on an image opens it in the overlay, with the other images of the text to go through.
  const openClickedImage = (event: MouseEvent<HTMLDivElement>) => {
    if (!(event.target instanceof HTMLImageElement) || !container.current) return;
    const opened = imagesOfText(container.current, event.target);
    if (opened) openImages(opened.images, opened.index);
  };
  return (
    <div
      ref={container}
      className="markdown"
      onClick={openClickedImage}
      onErrorCapture={(event) => void replaceDeletedImage(event)}
      dangerouslySetInnerHTML={{ __html: root.innerHTML }}
    />
  );
}
