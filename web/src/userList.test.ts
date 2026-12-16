// Run with `npm test`.
import assert from "node:assert/strict";
import { test } from "node:test";
import type { AdminUser } from "./types.ts";
import { inactiveFor, sortUsers } from "./userList.ts";

const NOW = Date.parse("2026-12-16T12:00:00Z");
const daysAgo = (days: number) => new Date(NOW - days * 24 * 60 * 60 * 1000).toISOString();

const user = (name: string, lastLoginDaysAgo: number | null, lastActiveDaysAgo: number | null) =>
  ({
    name,
    last_login_at: lastLoginDaysAgo === null ? null : daysAgo(lastLoginDaysAgo),
    last_active_at: lastActiveDaysAgo === null ? null : daysAgo(lastActiveDaysAgo),
  }) as AdminUser;

const ada = user("ada", 40, 2);
const bob = user("Bob", 3, 30);
const cy = user("cy", null, null);
const users = [bob, cy, ada];
const names = (list: AdminUser[]) => list.map((u) => u.name);

test("sorts by name, ignoring case", () => {
  assert.deepEqual(names(sortUsers(users, "name", false)), ["ada", "Bob", "cy"]);
  assert.deepEqual(names(sortUsers(users, "name", true)), ["cy", "Bob", "ada"]);
});

test("sorts by last login and last active, never first when ascending", () => {
  assert.deepEqual(names(sortUsers(users, "last_login", false)), ["cy", "ada", "Bob"]);
  assert.deepEqual(names(sortUsers(users, "last_active", true)), ["ada", "Bob", "cy"]);
});

test("ties fall back to the name", () => {
  const twins = [user("zed", null, null), user("amy", null, null)];
  assert.deepEqual(names(sortUsers(twins, "last_active", true)), ["amy", "zed"]);
});

test("does not change the list it is given", () => {
  sortUsers(users, "name", false);
  assert.deepEqual(names(users), ["Bob", "cy", "ada"]);
});

test("inactive for more than N days includes users who were never active", () => {
  assert.deepEqual(names(inactiveFor(users, 7, NOW)), ["Bob", "cy"]);
  assert.deepEqual(names(inactiveFor(users, 1, NOW)), ["Bob", "cy", "ada"]);
  assert.deepEqual(names(inactiveFor(users, 60, NOW)), ["cy"]);
});

test("no valid number of days keeps everyone", () => {
  assert.equal(inactiveFor(users, 0, NOW), users);
  assert.equal(inactiveFor(users, NaN, NOW), users);
});
