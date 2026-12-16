import { useLayoutEffect, useRef, useState, type ClipboardEvent, type KeyboardEvent } from "react";
import { errorMessage } from "../api";
import { CardPicker, type CardPickerHandle } from "../components/CardPicker";
import { useOnline } from "../online";
import { useSession } from "../session";
import type { SearchResult } from "../types";
import { MemberPicker } from "./MemberPicker";
import { buildChip, cardToken, splitBody, userToken } from "./refs";
import type { ChatMember, ChatRefs } from "./types";

/** The `#` or `@` the user is typing, with the text of the editor it sits in. */
interface Trigger {
  kind: "card" | "user";
  query: string;
  node: Text;
  /** Offsets of the trigger character and of the caret in node. */
  start: number;
  end: number;
}

const TRIGGER_PATTERN = /(?:^|\s)([#@])([^\s#@]*)$/;

function findTrigger(editor: HTMLElement): Trigger | null {
  const selection = window.getSelection();
  const node = selection?.anchorNode;
  if (!selection?.isCollapsed || node?.nodeType !== Node.TEXT_NODE || !editor.contains(node)) return null;
  const end = selection.anchorOffset;
  const match = TRIGGER_PATTERN.exec((node as Text).data.slice(0, end));
  if (!match) return null;
  return { kind: match[1] === "#" ? "card" : "user", query: match[2], node: node as Text, start: end - match[2].length - 1, end };
}

/** The message text the editor shows: chips become their tokens, line breaks become newlines. */
function serialize(root: Node): string {
  let text = "";
  for (const node of root.childNodes) {
    if (node.nodeType === Node.TEXT_NODE) {
      text += (node as Text).data.replaceAll(" ", " ");
    } else if (node instanceof HTMLElement && node.dataset.ref) {
      text += node.dataset.ref;
    } else if (node instanceof HTMLBRElement) {
      text += "\n";
    } else if (node instanceof HTMLElement) {
      // Browsers wrap lines they create themselves in divs.
      if (text && !text.endsWith("\n")) text += "\n";
      text += serialize(node);
    }
  }
  return text;
}

function makeChip(part: Parameters<typeof buildChip>[0], refs: ChatRefs, meId: string): HTMLSpanElement {
  const chip = buildChip(part, refs, meId);
  chip.contentEditable = "false";
  return chip;
}

function fillEditor(editor: HTMLElement, body: string, refs: ChatRefs, meId: string) {
  const nodes: Node[] = [];
  for (const part of splitBody(body)) {
    if ("text" in part) {
      part.text.split("\n").forEach((line, index) => {
        if (index > 0) nodes.push(document.createElement("br"));
        if (line) nodes.push(document.createTextNode(line));
      });
    } else {
      nodes.push(makeChip(part, refs, meId));
    }
  }
  editor.replaceChildren(...nodes);
}

function moveCaretToEnd(editor: HTMLElement) {
  const selection = window.getSelection();
  selection?.selectAllChildren(editor);
  selection?.collapseToEnd();
}

interface ChatComposerProps {
  /** The people `@` offers. */
  members: ChatMember[];
  placeholder: string;
  /** A message to edit; refs give its chips their titles. */
  initial?: { body: string; refs: ChatRefs };
  autoFocus?: boolean;
  onSubmit: (body: string) => Promise<void>;
  /** Shows a cancel button and makes Escape cancel. */
  onCancel?: () => void;
}

/**
 * The message editor. Enter sends and Shift+Enter starts a new line. `#` offers cards (search)
 * and `@` the members of the channel; the choice becomes a chip in the text and is stored as
 * #card:<id> / @user:<id>. It is a contenteditable element because a textarea cannot hold chips.
 */
export function ChatComposer({ members, placeholder, initial, autoFocus, onSubmit, onCancel }: ChatComposerProps) {
  const { user } = useSession();
  const meId = user?.id ?? "";
  const editorRef = useRef<HTMLDivElement>(null);
  const pickerRef = useRef<CardPickerHandle>(null);
  const [trigger, setTrigger] = useState<Trigger | null>(null);
  const [isEmpty, setIsEmpty] = useState(!initial);
  const [isSending, setIsSending] = useState(false);
  const { isOffline } = useOnline();
  const [error, setError] = useState("");

  useLayoutEffect(() => {
    const editor = editorRef.current!;
    if (initial) fillEditor(editor, initial.body, initial.refs, meId);
    if (autoFocus) {
      editor.focus();
      moveCaretToEnd(editor);
    }
    // Only the first render sets the text up; later changes belong to the user.
  }, []);

  const updateState = () => {
    const editor = editorRef.current!;
    setIsEmpty(serialize(editor).trim() === "");
    setTrigger(findTrigger(editor));
  };

  const insertChip = (part: Parameters<typeof buildChip>[0], refs: ChatRefs) => {
    if (!trigger) return;
    const range = document.createRange();
    range.setStart(trigger.node, trigger.start);
    range.setEnd(trigger.node, trigger.end);
    range.deleteContents();
    const chip = makeChip(part, refs, meId);
    const space = document.createTextNode(" ");
    range.insertNode(space);
    range.insertNode(chip);
    const selection = window.getSelection();
    selection?.collapse(space, 1);
    setTrigger(null);
    setIsEmpty(false);
  };

  const pickCard = (card: SearchResult) =>
    insertChip({ kind: "card", id: card.id, token: cardToken(card.id) }, { cards: { [card.id]: { title: card.title, board_id: card.board_id } }, users: {} });

  const pickMember = (member: ChatMember) =>
    insertChip({ kind: "user", id: member.id, token: userToken(member.id) }, { cards: {}, users: { [member.id]: { name: member.name, avatar_color: member.avatar_color, avatar_url: member.avatar_url, bot: member.bot } } });

  const submit = async () => {
    const editor = editorRef.current!;
    const body = serialize(editor).trim();
    if (!body || isSending) return;
    setIsSending(true);
    setError("");
    try {
      await onSubmit(body);
      editor.replaceChildren();
      setIsEmpty(true);
    } catch (problem) {
      setError(errorMessage(problem));
    } finally {
      setIsSending(false);
    }
  };

  const onKeyDown = (event: KeyboardEvent) => {
    if (event.nativeEvent.isComposing) return;
    if (trigger) {
      if (event.key === "Escape") {
        event.preventDefault();
        setTrigger(null);
        return;
      }
      if (pickerRef.current?.handleKeyDown(event)) {
        event.preventDefault();
        return;
      }
    }
    if (event.key === "Enter" && event.shiftKey) {
      event.preventDefault();
      document.execCommand("insertLineBreak");
    } else if (event.key === "Enter") {
      event.preventDefault();
      void submit();
    } else if (event.key === "Escape" && onCancel) {
      onCancel();
    }
  };

  // Pasted formatting would bring markup into the editor that serialize does not know.
  const onPaste = (event: ClipboardEvent) => {
    event.preventDefault();
    document.execCommand("insertText", false, event.clipboardData.getData("text/plain"));
  };

  return (
    <div className="chat-composer">
      {trigger && (
        <div className="chat-picker">
          {trigger.kind === "card" ? (
            <CardPicker ref={pickerRef} query={trigger.query} onPick={pickCard} />
          ) : (
            <MemberPicker ref={pickerRef} members={members} query={trigger.query} onPick={pickMember} />
          )}
        </div>
      )}
      <div
        ref={editorRef}
        className={`chat-editor ${isEmpty ? "is-empty" : ""}`}
        contentEditable={!isSending && !isOffline}
        role="textbox"
        aria-multiline="true"
        aria-label={placeholder}
        data-placeholder={isOffline ? "Offline" : placeholder}
        onInput={updateState}
        onKeyUp={(event) => event.key.startsWith("Arrow") && updateState()}
        onClick={updateState}
        onKeyDown={onKeyDown}
        onPaste={onPaste}
        suppressContentEditableWarning
      />
      {error && <p className="form-error">{error}</p>}
      <div className="chat-composer-actions">
        <span className="chat-composer-hint">Enter sends · Shift+Enter new line · # card · @ person</span>
        {onCancel && (
          <button type="button" className="button" onClick={onCancel}>
            Cancel
          </button>
        )}
        <button type="button" className="button primary" disabled={isEmpty || isSending || isOffline} onClick={() => void submit()}>
          {initial ? "Save" : "Send"}
        </button>
      </div>
    </div>
  );
}
