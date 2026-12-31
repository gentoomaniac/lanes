import assert from "node:assert/strict";
import { test } from "node:test";
import type { BoardLogItem, Label, List } from "../types.ts";
import { describeLogEntry, groupsOfSearch, searchOfGroups, toggledGroups } from "./logEntries.ts";

const view = {
  lists: [{ id: "todo", title: "To do" }] as List[],
  members: [],
  labels: [] as Label[],
};

const entry = (kind: string, data: Record<string, unknown>, fields: Partial<BoardLogItem> = {}): BoardLogItem => ({
  id: "1",
  kind,
  user_id: "anna",
  user_name: "Anna",
  avatar_color: null,
  avatar_url: null,
  created_at: "2026-12-31T10:00:00Z",
  card_id: null,
  card_title: null,
  data,
  subject_user_name: null,
  subject_team_name: null,
  ...fields,
});

test("people are named as they are now, and an account that is gone is said so", () => {
  const bob = { subject_user_name: "Bob" };
  assert.equal(describeLogEntry(entry("board_member_added", { user_id: "bob", role: "editor" }, bob), view), "added Bob to the board as editor");
  assert.equal(describeLogEntry(entry("board_member_added", { user_id: "gone", role: "viewer" }), view), "added a removed account to the board as viewer");
  assert.equal(describeLogEntry(entry("board_member_removed", { user_id: "bob", role: "editor" }, bob), view), "removed Bob from the board");
  assert.equal(describeLogEntry(entry("board_member_removed", { user_id: "bob", role: "editor", left: true }, bob), view), "left the board");
  assert.equal(describeLogEntry(entry("board_member_removed", { user_id: "bot", role: "editor", reason: "bot_retired" }, { subject_user_name: "Triage", user_id: null }), view), "Triage left the board because the bot was deleted");
  assert.equal(describeLogEntry(entry("board_member_role_changed", { user_id: "bob", from: "editor", to: "viewer" }, bob), view), "changed the role of Bob from editor to viewer");
});

test("a team is named only when the server named it", () => {
  const named = { subject_team_name: "Guests" };
  assert.equal(describeLogEntry(entry("board_team_added", { team_id: "t", role: "viewer" }, named), view), 'added the team "Guests" to the board as viewer');
  assert.equal(describeLogEntry(entry("board_team_added", { team_id: "t", role: "viewer" }), view), "added a team to the board as viewer");
  assert.equal(describeLogEntry(entry("board_team_role_changed", { team_id: "t", from: "viewer", to: "editor" }, named), view), 'changed the role of the team "Guests" on the board from viewer to editor');
  assert.equal(describeLogEntry(entry("board_team_removed", { team_id: "t", role: "editor" }), view), "removed a team from the board");
});

test("a list that was deleted is named by the title the row kept", () => {
  assert.equal(describeLogEntry(entry("list_deleted", { list_id: "gone", title: "Backlog", cards: 3 }), view), 'deleted the list "Backlog" with 3 cards');
  assert.equal(describeLogEntry(entry("list_renamed", { list_id: "todo", from: "Doing", to: "In progress" }), view), 'renamed the list "Doing" to "In progress"');
});

test("a card that is gone is a deleted card, and its row says what it was", () => {
  assert.equal(describeLogEntry(entry("card_deleted", { card_id: "c", number: 149, title: "Fix login", list_id: "todo" }), view), 'deleted the card "Fix login"');
  assert.equal(describeLogEntry(entry("card_created", { list_id: "todo", title: "Fix login" }), view), "added a deleted card to To do");
  assert.equal(describeLogEntry(entry("card_created", { list_id: "todo", title: "Fix login" }, { card_id: "c", card_title: "Fix login" }), view), "added a card to To do");
});

test("a card that came from another board does not name a list of that board", () => {
  const rehomed = entry("card_created", { list_id: "a-list-of-the-other-board", title: "Fix login" }, { card_id: "c", card_title: "Fix login" });
  assert.equal(describeLogEntry(rehomed, view), "added a card to another list");
});

test("the cards that moved between boards are worded as the reader may know them", () => {
  const left = entry("card_left_board", { number: 149, ref: "LT-149", title: "Fix login" }, { card_id: "c", card_title: "Fix login" });
  assert.equal(describeLogEntry(left, view), "moved LT-149 to another board");
  const moved = entry("card_moved_board", { to_ref: "SL-123", to_board_title: "Side" }, { card_id: "c", card_title: "Fix login" });
  assert.equal(describeLogEntry(moved, view), "moved a card from another board to SL-123 (Side)");
});

test("the filter of the log lives in the address", () => {
  assert.deepEqual(groupsOfSearch(""), ["lists", "people", "cards", "board", "labels", "automation"]);
  assert.deepEqual(groupsOfSearch("?type=people,lists"), ["lists", "people"]);
  assert.deepEqual(groupsOfSearch("?type=bogus"), ["lists", "people", "cards", "board", "labels", "automation"]);
  assert.equal(searchOfGroups(["lists", "people"]), "?type=lists,people");
  assert.equal(searchOfGroups(groupsOfSearch("")), "");
});

test("a click hides or shows a group, and the last one shown stays", () => {
  const all = groupsOfSearch("");
  assert.deepEqual(toggledGroups(all, "cards"), ["lists", "people", "board", "labels", "automation"]);
  assert.deepEqual(toggledGroups(["lists"], "people"), ["lists", "people"]);
  assert.deepEqual(toggledGroups(["lists"], "lists"), all);
});
