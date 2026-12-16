// Sorting and filtering of the admin user list. The list is loaded in full, so this runs in the
// browser.
import type { AdminUser } from "./types";

export type UserSortKey = "name" | "last_login" | "last_active";

const DAY_MS = 24 * 60 * 60 * 1000;

// A user who never logged in or was never active counts as longer ago than any date.
const timeOf = (iso: string | null) => (iso ? Date.parse(iso) : -Infinity);

function compare(a: AdminUser, b: AdminUser, key: UserSortKey): number {
  if (key === "name") return a.name.localeCompare(b.name, undefined, { sensitivity: "base" });
  const field = key === "last_login" ? "last_login_at" : "last_active_at";
  const [x, y] = [timeOf(a[field]), timeOf(b[field])];
  return x === y ? 0 : x < y ? -1 : 1;
}

// sortUsers returns a sorted copy. Ties keep the order by name.
export function sortUsers(users: AdminUser[], key: UserSortKey, descending: boolean): AdminUser[] {
  const sign = descending ? -1 : 1;
  return [...users].sort((a, b) => sign * compare(a, b, key) || compare(a, b, "name"));
}

// inactiveFor keeps the users who were last active more than `days` days before `now`, those who
// never were included. Without a valid number of days it keeps everyone.
export function inactiveFor(users: AdminUser[], days: number, now: number): AdminUser[] {
  if (!(days > 0)) return users;
  return users.filter((user) => timeOf(user.last_active_at) < now - days * DAY_MS);
}
