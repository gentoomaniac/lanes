// Run with `npm test`.
import assert from "node:assert/strict";
import { test } from "node:test";
import type { MyFile } from "../../types.ts";
import { cutoffAtEndOf, cutoffDaysAgo, fileKey, placeOf, toggled, withoutFiles } from "./myFiles.ts";

const file = (fields: Partial<MyFile>): MyFile => ({
  source: "attachment",
  id: "f1",
  filename: "plan.pdf",
  content_type: "application/pdf",
  size_bytes: 10,
  created_at: "2026-01-01T00:00:00Z",
  kind: "card",
  is_readable: true,
  board_id: null,
  board_title: null,
  card_id: null,
  card_title: null,
  channel_id: null,
  channel_name: null,
  team_id: null,
  team_name: null,
  can_delete: true,
  in_inbox: false,
  ...fields,
});

test("a file in a card leads to the card", () => {
  const place = placeOf(file({ board_id: "b1", board_title: "Work", card_id: "c1", card_title: "Ship it" }));
  assert.deepEqual(place, { label: "Work › Ship it", path: "/b/b1/c/c1" });
});

test("a chat file leads to its channel and a team photo to the team", () => {
  assert.deepEqual(placeOf(file({ source: "chat_file", kind: "chat", channel_id: "ch1", channel_name: "Crew" })), { label: "Chat: Crew", chatChannelId: "ch1" });
  assert.deepEqual(placeOf(file({ source: "background_photo", kind: "board_photo", team_id: "t1", team_name: "Design" })), { label: "Photos of Design", path: "/settings/teams/t1/boards" });
  assert.deepEqual(placeOf(file({ source: "background_photo", kind: "board_photo" })), { label: "Your board photos" });
});

test("a place the user cannot read is not named, whatever the file carries", () => {
  const place = placeOf(file({ is_readable: false, board_id: "b1", board_title: "Secret", card_id: "c1", card_title: "Plan" }));
  assert.deepEqual(place, { label: "A place you can no longer open" });
});

test("a file of the inbox is named as that, and leads to the inbox page, with no card", () => {
  const place = placeOf(file({ is_readable: false, in_inbox: true }));
  assert.deepEqual(place, { label: "In your inbox", path: "/inbox" });
});

test("deleted files leave the list by their source and id, not their id alone", () => {
  const chat = file({ source: "chat_file", id: "f1" });
  const attachment = file({ id: "f1" });
  assert.deepEqual(withoutFiles([chat, attachment], new Set([fileKey(chat)])), [attachment]);
});

test("toggling adds a key, then takes it out again, without changing the original", () => {
  const none = new Set<string>();
  const one = toggled(none, "a");
  assert.deepEqual([...one], ["a"]);
  assert.equal(none.size, 0);
  assert.equal(toggled(one, "a").size, 0);
});

test("the cleanup cutoffs", () => {
  assert.equal(cutoffDaysAgo(30, new Date(2026, 11, 31, 12)).getTime(), new Date(2026, 11, 1, 12).getTime());
  assert.equal(cutoffAtEndOf("2026-06-01")?.getTime(), new Date(2026, 5, 1, 23, 59, 59, 999).getTime());
  assert.equal(cutoffAtEndOf(""), null);
});
