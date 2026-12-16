import { useEffect, useState } from "react";
import { BotBadge } from "./BotBadge";
import { api } from "../api";
import type { User } from "../types";
import { Avatar } from "./Avatar";

const SEARCH_DEBOUNCE_MS = 250;

interface UserSearchProps {
  /** Users that are already members and should not be offered. */
  excludedUserIds: string[];
  /** Leaves bots out, where only a person makes sense (the new owner of a board). */
  isPeopleOnly?: boolean;
  onPick: (user: User) => void;
}

/** Search box over /api/users?q=; clicking a result calls onPick. */
export function UserSearch({ excludedUserIds, isPeopleOnly, onPick }: UserSearchProps) {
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
          .filter((user) => !excludedUserIds.includes(user.id) && !(isPeopleOnly && user.is_bot))
          .map((user) => (
            <li key={user.id}>
              <button
                className="menu-item"
                onClick={() => {
                  onPick(user);
                  setQuery("");
                }}
              >
                <Avatar name={user.name} color={user.avatar_color} url={user.avatar_url} size="sm" bot={user.bot} />
                <span>
                  {user.name} {user.is_bot ? <BotBadge owner={user.bot_owner} kind={user.bot_owner_kind} /> : <span className="hint">{user.email}</span>}
                </span>
              </button>
            </li>
          ))}
      </ul>
    </div>
  );
}
