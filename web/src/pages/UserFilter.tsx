import { useEffect, useRef, useState, type KeyboardEvent } from "react";
import { api } from "../api";
import type { AdminUser } from "../types";

const MAX_SUGGESTIONS = 8;

interface UserFilterProps {
  value: AdminUser | null;
  onChange: (user: AdminUser | null) => void;
}

/** Picks one user out of all accounts, deactivated ones included (marked), by name or email. */
export function UserFilter({ value, onChange }: UserFilterProps) {
  const [users, setUsers] = useState<AdminUser[]>([]);
  const [query, setQuery] = useState("");
  const [isOpen, setIsOpen] = useState(false);
  const [activeIndex, setActiveIndex] = useState(0);
  const containerRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    api.get<AdminUser[]>("/admin/users").then(setUsers, () => setUsers([]));
  }, []);

  useEffect(() => {
    if (!isOpen) return;
    const closeOnOutsideClick = (event: MouseEvent) => {
      if (!containerRef.current?.contains(event.target as Node)) setIsOpen(false);
    };
    document.addEventListener("mousedown", closeOnOutsideClick);
    return () => document.removeEventListener("mousedown", closeOnOutsideClick);
  }, [isOpen]);

  const needle = query.trim().toLowerCase();
  const matches = needle ? users.filter((user) => user.name.toLowerCase().includes(needle) || user.email.toLowerCase().includes(needle)) : [];
  const suggestions = matches.slice(0, MAX_SUGGESTIONS);
  const isListShown = isOpen && suggestions.length > 0;

  const pick = (user: AdminUser) => {
    onChange(user);
    setQuery("");
    setIsOpen(false);
  };

  const handleKey = (event: KeyboardEvent) => {
    if (event.key === "Escape") {
      setIsOpen(false);
    } else if (event.key === "ArrowDown" || event.key === "ArrowUp") {
      event.preventDefault();
      setIsOpen(true);
      const step = event.key === "ArrowDown" ? 1 : suggestions.length - 1;
      setActiveIndex((current) => (current + step) % Math.max(suggestions.length, 1));
    } else if (event.key === "Enter" && isListShown) {
      event.preventDefault();
      pick(suggestions[activeIndex]);
    }
  };

  if (value) {
    return (
      <div className="user-filter">
        <span className="user-filter-chosen">
          {value.name}
          {value.deactivated && <span className="role-badge status-revoked">deactivated</span>}
        </span>
        <button className="icon-button" aria-label="Clear user filter" onClick={() => onChange(null)}>
          ✕
        </button>
      </div>
    );
  }
  return (
    <div className="user-filter" ref={containerRef}>
      <input
        type="search"
        role="combobox"
        aria-expanded={isListShown}
        aria-controls="user-filter-options"
        aria-activedescendant={isListShown ? `user-filter-option-${activeIndex}` : undefined}
        aria-autocomplete="list"
        placeholder="Name or email"
        aria-label="Filter by user"
        value={query}
        onChange={(e) => {
          setQuery(e.target.value);
          setActiveIndex(0);
          setIsOpen(true);
        }}
        onFocus={() => setIsOpen(true)}
        onKeyDown={handleKey}
      />
      {isListShown && (
        <ul className="user-filter-results" id="user-filter-options" role="listbox" aria-label="Matching users">
          {suggestions.map((user, index) => (
            <li
              key={user.id}
              id={`user-filter-option-${index}`}
              role="option"
              aria-selected={index === activeIndex}
              className={`menu-item ${index === activeIndex ? "active" : ""}`}
              onMouseDown={(event) => {
                event.preventDefault();
                pick(user);
              }}
              onMouseEnter={() => setActiveIndex(index)}
            >
              {user.name} <span className="hint">{user.email}</span>
              {user.deactivated && <span className="role-badge status-revoked">deactivated</span>}
            </li>
          ))}
          {matches.length > MAX_SUGGESTIONS && (
            <li className="menu-note" role="presentation">
              Showing {MAX_SUGGESTIONS} of {matches.length}, keep typing
            </li>
          )}
        </ul>
      )}
    </div>
  );
}
