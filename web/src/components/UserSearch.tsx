import { useId, useMemo, useState } from "react";
import { MemberIdentity } from "./MemberIdentity";
import type { User } from "../types";
import { useDebouncedSearch } from "./useDebouncedSearch";
import { useListSelection } from "./useListSelection";

interface UserSearchProps {
  /** Users that are already members and should not be offered. */
  excludedUserIds: string[];
  /** Leaves bots out, where only a person makes sense (the new owner of a board). */
  isPeopleOnly?: boolean;
  onPick: (user: User) => void;
}

/**
 * Search box over /api/users?q= with the matches in a dropdown under it. Arrows move the
 * highlight, Enter or a click picks, Escape closes the list.
 */
export function UserSearch({ excludedUserIds, isPeopleOnly, onPick }: UserSearchProps) {
  const [query, setQuery] = useState("");
  const [isDismissed, setIsDismissed] = useState(false);
  const listId = useId();
  const trimmed = query.trim();
  const found = useDebouncedSearch<User>(trimmed ? `/users?q=${encodeURIComponent(trimmed)}` : null);
  // The caller builds a new array on every render; a string keeps the candidates (and the highlight) steady.
  const excludedKey = excludedUserIds.join(",");
  const candidates = useMemo(() => {
    const excludedIds = new Set(excludedKey.split(","));
    return (found ?? []).filter((user) => !excludedIds.has(user.id) && !(isPeopleOnly && user.is_bot));
  }, [found, excludedKey, isPeopleOnly]);

  const pick = (user: User) => {
    onPick(user);
    setQuery("");
  };
  const { activeIndex, handleKeyDown } = useListSelection(candidates, pick);
  const isListShown = candidates.length > 0 && !isDismissed;

  return (
    <div className="user-search completion-anchor">
      <input
        role="combobox"
        aria-expanded={isListShown}
        aria-controls={listId}
        aria-autocomplete="list"
        aria-activedescendant={isListShown ? `${listId}-${activeIndex}` : undefined}
        placeholder="Search people by name or email"
        aria-label="Search people"
        value={query}
        onChange={(e) => {
          setQuery(e.target.value);
          setIsDismissed(false);
        }}
        onFocus={() => setIsDismissed(false)}
        onBlur={() => setIsDismissed(true)}
        onKeyDown={(event) => {
          if (!isListShown) return;
          if (event.key === "Escape") {
            // The dialog around the field must not take this Escape.
            event.preventDefault();
            setIsDismissed(true);
          } else if (handleKeyDown(event)) {
            event.preventDefault();
          }
        }}
      />
      {isListShown && (
        <ul className="user-results completion-popover" id={listId} role="listbox" aria-label="Matching people">
          {candidates.map((user, index) => (
            <li
              key={user.id}
              id={`${listId}-${index}`}
              role="option"
              aria-selected={index === activeIndex}
              className={`menu-item ${index === activeIndex ? "active" : ""}`}
              // mousedown, not click: the click would first blur the field and close the list.
              onMouseDown={(event) => {
                event.preventDefault();
                pick(user);
              }}
            >
              <MemberIdentity person={user} avatarSize="sm" showEmail />
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}
