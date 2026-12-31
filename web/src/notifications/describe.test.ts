import assert from "node:assert/strict";
import { test } from "node:test";
import { describe, isAutomationEntry } from "./describe.ts";
import type { NotificationEntry } from "./types.ts";

const entry = (fields: Partial<NotificationEntry>): NotificationEntry => ({
  id: 1,
  kind: "card_moved",
  reason: "watching",
  is_read: false,
  created_at: "2026-12-17T10:00:00Z",
  actor: null,
  card: { id: "c1", title: "Fix it", ref: "LT-1" },
  board: { id: "b1", title: "Work" },
  team: null,
  to_list: { id: "l1", title: "Done" },
  channel_id: null,
  data: {},
  ...fields,
});

test("a move or an added member that a team's automation made is described like any other, with no actor", () => {
  const automation = { automation_list_id: "l0" };
  assert.equal(isAutomationEntry(entry({ data: automation })), true);
  assert.deepEqual(describe(entry({ data: automation })), { action: "moved", subject: "LT-1 Fix it", suffix: "to Done" });
  assert.deepEqual(describe(entry({ kind: "card_member_added", data: automation })), { action: "added you to", subject: "LT-1 Fix it", suffix: "" });
});

test("an entry with an actor or no list is not the automation's", () => {
  const actor = { id: "u1", name: "Anna", avatar_color: "red", avatar_url: null };
  assert.equal(isAutomationEntry(entry({ actor, data: { automation_list_id: "l0" } })), false);
  assert.equal(isAutomationEntry(entry({ kind: "card_due_soon" })), false);
});

test("a card that moved here names the board it came from only when the server did", () => {
  assert.deepEqual(describe(entry({ kind: "card_moved_board", data: { from_ref: "LT-149" } })), { action: "moved", subject: "LT-1 Fix it", suffix: "from LT-149" });
  assert.deepEqual(describe(entry({ kind: "card_moved_board", data: {} })), { action: "moved", subject: "LT-1 Fix it", suffix: "from another board" });
});
