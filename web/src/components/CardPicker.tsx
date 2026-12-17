import { forwardRef, useImperativeHandle, type KeyboardEvent } from "react";
import { colorValue } from "../board/colors";
import type { SearchResult } from "../types";
import { useCardSearch } from "./useCardSearch";
import { useListSelection } from "./useListSelection";
import "./card-picker.css";

export interface CardPickerHandle {
  /**
   * Gives the picker the keys the text field it belongs to receives: arrows move the
   * highlight, Enter picks. Returns true when the key was used.
   */
  handleKeyDown: (event: KeyboardEvent) => boolean;
}

interface CardPickerProps {
  /** What the user typed; the picker searches the cards they can reach for it. */
  query: string;
  onPick: (card: SearchResult) => void;
  /** Also searches the public boards of others (the top bar search offers it, the chat does not). */
  includePublic?: boolean;
  /** The board a bare number like 42 is looked up on. */
  boardId?: string;
}

/**
 * The list of cards matching a query, with keyboard selection. It has no input of its own: the
 * caller owns the text field (top bar search, chat composer, ...), passes what was typed as
 * `query` and forwards key presses to `handleKeyDown` through a ref. It renders nothing until
 * there is a query.
 */
export const CardPicker = forwardRef<CardPickerHandle, CardPickerProps>(function CardPicker({ query, onPick, includePublic, boardId }, ref) {
  const results = useCardSearch(query, includePublic, boardId);
  const { activeIndex, handleKeyDown } = useListSelection(results, onPick);
  useImperativeHandle(ref, () => ({ handleKeyDown }));

  if (!results) return null;
  return (
    <ul className="card-picker">
      {results.length === 0 && <li className="card-picker-empty">No cards found.</li>}
      {results.map((result, index) => (
        <li key={result.id}>
          {/* mousedown, not click: the click would first move the focus out of the text field. */}
          <button
            type="button"
            className={`card-picker-result ${index === activeIndex ? "active" : ""}`}
            onMouseDown={(event) => {
              event.preventDefault();
              onPick(result);
            }}
          >
            <span className="card-picker-title">
              <span className="card-ref">{result.ref}</span> {result.title}
            </span>
            <span className="card-picker-where">
              {result.board_title} · {result.list_title}
            </span>
            {result.labels.length > 0 && (
              <span className="card-picker-labels">
                {result.labels.map((label) => (
                  <span key={label.id} className="card-picker-label" style={{ background: colorValue(label.color) }} title={label.name} />
                ))}
              </span>
            )}
          </button>
        </li>
      ))}
    </ul>
  );
});
