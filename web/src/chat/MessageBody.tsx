import type { KeyboardEvent, MouseEvent } from "react";
import { useNavigate } from "react-router";
import { Markdown } from "../components/Markdown";
import { useSession } from "../session";
import { buildChip, splitBody } from "./refs";
import type { ChatRefs } from "./types";

/** Elements whose text is shown as is: a reference in code stays a reference. */
const LITERAL_ELEMENTS = "code, pre, a";

/** Replaces the references in the text of the document with chips. */
function insertChips(root: HTMLElement, refs: ChatRefs, meId: string) {
  const texts: Text[] = [];
  const walker = document.createTreeWalker(root, NodeFilter.SHOW_TEXT);
  for (let node = walker.nextNode(); node; node = walker.nextNode()) {
    if (!node.parentElement?.closest(LITERAL_ELEMENTS)) texts.push(node as Text);
  }
  for (const text of texts) {
    const parts = splitBody(text.data);
    if (parts.every((part) => "text" in part)) continue;
    text.replaceWith(...parts.map((part) => ("text" in part ? part.text : buildChip(part, refs, meId))));
  }
}

/**
 * A message body: sanitized Markdown, with the references shown as chips; a card chip opens the
 * card. Card descriptions and comments are shown the same way, with their own class.
 */
export function MessageBody({ body, refs, className = "chat-body" }: { body: string; refs: ChatRefs; className?: string }) {
  const { user } = useSession();
  const navigate = useNavigate();

  const openChip = (target: EventTarget) => {
    const href = target instanceof Element ? target.closest<HTMLElement>("[data-href]")?.dataset.href : undefined;
    // Only app paths: the attribute can be forged in a message, and browsers read "//host" and
    // "/\host" as another site.
    if (!href || !/^\/(?![/\\])/.test(href)) return false;
    navigate(href);
    return true;
  };
  const onClick = (event: MouseEvent) => {
    if (openChip(event.target)) event.preventDefault();
  };
  const onKeyDown = (event: KeyboardEvent) => {
    if (event.key === "Enter" && openChip(event.target)) event.preventDefault();
  };

  return (
    // The chips are plain spans inside generated HTML, so the clicks are caught here.
    <div className={className} onClick={onClick} onKeyDown={onKeyDown}>
      <Markdown source={body} decorate={(root) => insertChips(root, refs, user?.id ?? "")} />
    </div>
  );
}
