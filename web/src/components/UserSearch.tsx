import { useEffect, useState } from "react";
import { api } from "../api";
import type { User } from "../types";
import { Avatar } from "./Avatar";

const SEARCH_DEBOUNCE_MS = 250;

interface UserSearchProps {
  /** Users that are already members and should not be offered. */
  excludedUserIds: string[];
  onPick: (user: User) => void;
}

/** Search box over /api/users?q=; clicking a result calls onPick. */
export function UserSearch({ excludedUserIds, onPick }: UserSearchProps) {
  const [query, setQuery] = useState("");
  const [results, setResults] = useState<User[]>([]);

  useEffect(() => {
    if (!query.trim()) {
      setResults([]);
      return;
    }
    const timer = setTimeout(() => {
      api.get<User[]>(`/users?q=${encodeURIComponent(query.trim())}`).then(setResults, () => setResults([]));
    }, SEARCH_DEBOUNCE_MS);
    return () => clearTimeout(timer);
  }, [query]);

  return (
    <div className="user-search">
      <input placeholder="Search people by name or email" aria-label="Search people" value={query} onChange={(e) => setQuery(e.target.value)} />
      <ul className="user-results">
        {results
          .filter((user) => !excludedUserIds.includes(user.id))
          .map((user) => (
            <li key={user.id}>
              <button
                className="menu-item"
                onClick={() => {
                  onPick(user);
                  setQuery("");
                }}
              >
                <Avatar name={user.name} color={user.avatar_color} url={user.avatar_url} size="sm" />
                <span>
                  {user.name} <span className="hint">{user.email}</span>
                </span>
              </button>
            </li>
          ))}
      </ul>
    </div>
  );
}
