import { useEffect, useRef, useState, type KeyboardEvent } from "react";
import { useNavigate } from "react-router";
import { api } from "../api";
import { colorValue } from "../board/colors";
import type { SearchResult } from "../types";
import { Icon } from "./Icon";
import { useShortcut } from "./useShortcut";
import "./search-box.css";

const SEARCH_DEBOUNCE_MS = 250;
/** Lets a click on a result land before the blur closes the dropdown. */
const CLOSE_DELAY_MS = 150;

/** Top bar search over all cards the user can reach; `/` focuses it, a click opens the card. */
export function SearchBox() {
  const navigate = useNavigate();
  const inputRef = useRef<HTMLInputElement>(null);
  const [query, setQuery] = useState("");
  const [results, setResults] = useState<SearchResult[] | null>(null);
  const [isOpen, setIsOpen] = useState(false);
  const [activeIndex, setActiveIndex] = useState(0);

  useShortcut("/", () => inputRef.current?.focus());

  useEffect(() => {
    const trimmed = query.trim();
    if (!trimmed) {
      setResults(null);
      return;
    }
    // A slow response for an older query must not replace the results of the current one.
    let isStale = false;
    const timer = setTimeout(() => {
      api.get<SearchResult[]>(`/search?q=${encodeURIComponent(trimmed)}`).then(
        (found) => {
          if (isStale) return;
          setResults(found);
          setActiveIndex(0);
        },
        () => !isStale && setResults([]),
      );
    }, SEARCH_DEBOUNCE_MS);
    return () => {
      isStale = true;
      clearTimeout(timer);
    };
  }, [query]);

  const close = () => {
    setIsOpen(false);
    inputRef.current?.blur();
  };

  const open = (result: SearchResult) => {
    close();
    setQuery("");
    navigate(`/b/${result.board_id}/c/${result.id}`);
  };

  const onKeyDown = (event: KeyboardEvent) => {
    if (event.key === "Escape") {
      setQuery("");
      close();
    } else if (event.key === "ArrowDown" && results?.length) {
      event.preventDefault();
      setActiveIndex((index) => (index + 1) % results.length);
    } else if (event.key === "ArrowUp" && results?.length) {
      event.preventDefault();
      setActiveIndex((index) => (index + results.length - 1) % results.length);
    } else if (event.key === "Enter" && results?.[activeIndex]) {
      open(results[activeIndex]);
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
      {isOpen && results && (
        <ul className="search-results">
          {results.length === 0 && <li className="search-empty">No cards found.</li>}
          {results.map((result, index) => (
            <li key={result.id}>
              <button className={`search-result ${index === activeIndex ? "active" : ""}`} onClick={() => open(result)}>
                <span className="search-result-title">{result.title}</span>
                <span className="search-result-where">
                  {result.board_title} · {result.list_title}
                </span>
                {result.labels.length > 0 && (
                  <span className="search-result-labels">
                    {result.labels.map((label) => (
                      <span key={label.id} className="search-label" style={{ background: colorValue(label.color) }} title={label.name} />
                    ))}
                  </span>
                )}
              </button>
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}
