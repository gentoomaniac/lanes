import { useRef, useState, type KeyboardEvent } from "react";
import { useNavigate } from "react-router";
import { useOpenBoardId } from "../board/openBoard";
import { memberCardPath } from "../board/paths";
import type { SearchResult } from "../types";
import { CardPicker, type CardPickerHandle } from "./CardPicker";
import { Icon } from "./Icon";
import { useShortcut } from "./useShortcut";
import "./search-box.css";

/** Lets a click on a result land before the blur closes the dropdown. */
const CLOSE_DELAY_MS = 150;

/** Top bar search over all cards the user can reach; `/` focuses it, a click opens the card. */
export function SearchBox() {
  const navigate = useNavigate();
  const inputRef = useRef<HTMLInputElement>(null);
  const [query, setQuery] = useState("");
  const pickerRef = useRef<CardPickerHandle>(null);
  const [isOpen, setIsOpen] = useState(false);
  const [includePublic, setIncludePublic] = useState(false);
  // A bare card number (42) is looked up on the board that is open.
  const openBoardId = useOpenBoardId();

  useShortcut("/", () => inputRef.current?.focus());

  const close = () => {
    setIsOpen(false);
    inputRef.current?.blur();
  };

  const open = (result: SearchResult) => {
    close();
    setQuery("");
    // Only the search over public boards finds cards of boards without a role.
    navigate(includePublic ? `/b/${result.board_id}/c/${result.id}` : memberCardPath(result.ref));
  };

  const onKeyDown = (event: KeyboardEvent) => {
    if (event.key === "Escape") {
      setQuery("");
      close();
    } else if (pickerRef.current?.handleKeyDown(event)) {
      event.preventDefault();
    }
  };

  return (
    <div className="search-box" role="search">
      <Icon name="search" size={16} />
      <input
        ref={inputRef}
        type="search"
        placeholder="Search cards"
        aria-label="Search cards"
        title="Search cards (/)"
        value={query}
        onChange={(event) => setQuery(event.target.value)}
        onFocus={() => setIsOpen(true)}
        onBlur={() => setTimeout(() => setIsOpen(false), CLOSE_DELAY_MS)}
        onKeyDown={onKeyDown}
      />
      {isOpen && query.trim() && (
        <div className="search-results">
          {/* Keeps the focus in the input, whose blur would close the dropdown. */}
          <label className="search-option" onMouseDown={(event) => event.preventDefault()}>
            <input type="checkbox" checked={includePublic} onChange={(event) => setIncludePublic(event.target.checked)} />
            Include public boards
          </label>
          <CardPicker ref={pickerRef} query={query} onPick={open} includePublic={includePublic} boardId={openBoardId} />
        </div>
      )}
    </div>
  );
}
