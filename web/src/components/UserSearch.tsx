import { useState } from "react";
import { MemberIdentity } from "./MemberIdentity";
import type { User } from "../types";
import { useDebouncedSearch } from "./useDebouncedSearch";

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
  const trimmed = query.trim();
  const results = useDebouncedSearch<User>(trimmed ? `/users?q=${encodeURIComponent(trimmed)}` : null) ?? [];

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
                <MemberIdentity person={user} avatarSize="sm" showEmail />
              </button>
            </li>
          ))}
      </ul>
    </div>
  );
}
