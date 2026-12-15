import { useEffect, useState } from "react";
import { api } from "../api";
import type { AdminUser } from "../types";

interface UserFilterProps {
  value: AdminUser | null;
  onChange: (user: AdminUser | null) => void;
}

/** Picks one user out of all accounts, deactivated ones included (marked), by name or email. */
export function UserFilter({ value, onChange }: UserFilterProps) {
  const [users, setUsers] = useState<AdminUser[]>([]);
  const [query, setQuery] = useState("");

  useEffect(() => {
    api.get<AdminUser[]>("/admin/users").then(setUsers, () => setUsers([]));
  }, []);

  const needle = query.trim().toLowerCase();
  const matches = needle ? users.filter((user) => user.name.toLowerCase().includes(needle) || user.email.toLowerCase().includes(needle)) : [];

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
    <div className="user-filter">
      <input type="search" placeholder="Name or email" aria-label="Filter by user" value={query} onChange={(e) => setQuery(e.target.value)} />
      {matches.length > 0 && (
        <ul className="user-filter-results">
          {matches.slice(0, 8).map((user) => (
            <li key={user.id}>
              <button
                className="menu-item"
                onClick={() => {
                  onChange(user);
                  setQuery("");
                }}
              >
                {user.name} <span className="hint">{user.email}</span>
                {user.deactivated && <span className="role-badge status-revoked">deactivated</span>}
              </button>
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}
