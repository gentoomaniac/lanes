import { useRef, useState, type Dispatch, type KeyboardEvent, type SetStateAction, type SyntheticEvent } from "react";
import type { SearchResult } from "../types";
import { CardPicker, type CardPickerHandle } from "./CardPicker";
import type { EditRefs } from "./editRefs";

/** The `#` and what follows it up to the caret, which has to start a word. */
const HASH_BEFORE_CARET = /(?:^|\s)#([^\s#]*)$/;

interface HashTrigger {
  query: string;
  /** Offsets of the `#` and of the caret in the text. */
  start: number;
  end: number;
  field: HTMLTextAreaElement;
}

/**
 * The `#` card picker of a Markdown text field: typing `#` and a number (42, LT-42) or title
 * words offers the cards the writer can read, and the choice is written into the text as #LT-42,
 * which `editRefs` turns into #card:<id> when the text is saved (see "Card numbers and board
 * slugs" in docs/design.md). Typed text is never converted. Spread `fieldProps` on the textarea,
 * call `handleKeyDown` first in its key handler (true: the key was used) and render `picker`
 * below it. `boardId` is where a bare number is looked up.
 */
export function useCardTokenPicker(setText: Dispatch<SetStateAction<string>>, boardId: string, editRefs: EditRefs) {
  const [trigger, setTrigger] = useState<HashTrigger | null>(null);
  const pickerRef = useRef<CardPickerHandle>(null);

  const syncTrigger = (event: SyntheticEvent<HTMLTextAreaElement>) => {
    const field = event.currentTarget;
    const beforeCaret = field.value.slice(0, field.selectionStart);
    const match = HASH_BEFORE_CARET.exec(beforeCaret);
    setTrigger(match ? { query: match[1], start: beforeCaret.length - match[1].length - 1, end: beforeCaret.length, field } : null);
  };

  const pick = (card: SearchResult) => {
    if (!trigger) return;
    const { start, end, field } = trigger;
    const token = `${editRefs.pick(card)} `;
    setText((current) => current.slice(0, start) + token + current.slice(end));
    setTrigger(null);
    // React puts the caret at the end of the text it rendered; the user is after the token.
    requestAnimationFrame(() => {
      field.focus();
      field.setSelectionRange(start + token.length, start + token.length);
    });
  };

  const handleKeyDown = (event: KeyboardEvent): boolean => {
    if (!trigger) return false;
    if (event.key === "Escape") {
      event.preventDefault();
      event.stopPropagation();
      setTrigger(null);
      return true;
    }
    if (!pickerRef.current?.handleKeyDown(event)) return false;
    event.preventDefault();
    return true;
  };

  const fieldProps = {
    onInput: syncTrigger,
    onClick: syncTrigger,
    onKeyUp: (event: KeyboardEvent<HTMLTextAreaElement>) => event.key.startsWith("Arrow") && syncTrigger(event),
  };

  const picker = trigger && (
    <div className="card-token-picker">
      <CardPicker ref={pickerRef} query={trigger.query} boardId={boardId} onPick={pick} />
    </div>
  );
  return { fieldProps, handleKeyDown, picker };
}
