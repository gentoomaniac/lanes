// Run with `npm test`.
import assert from "node:assert/strict";
import { test } from "node:test";
import { withLiveEntries } from "./liveEntries.ts";
import type { NotificationEntry } from "./types.ts";

const entry = (id: number, reason = "watching") => ({ id, reason, is_read: false }) as NotificationEntry;
const ids = (entries: NotificationEntry[]) => entries.map((e) => e.id);
const anything = () => true;

test("keeps what arrived live and is newer than the loaded page", () => {
  assert.deepEqual(ids(withLiveEntries([entry(5), entry(4)], [entry(7), entry(6), entry(5)], anything)), [7, 6, 5, 4]);
});

test("keeps live entries while the page was empty or nothing was shown yet", () => {
  assert.deepEqual(ids(withLiveEntries([], [entry(3)], anything)), [3]);
  assert.deepEqual(ids(withLiveEntries([entry(1)], null, anything)), [1]);
});

test("drops entries of the old filter and ones the page already has", () => {
  const onlyChat = (candidate: NotificationEntry) => candidate.reason === "chat";
  assert.deepEqual(ids(withLiveEntries([entry(9, "chat")], [entry(12), entry(11, "chat"), entry(9, "chat")], onlyChat)), [11, 9]);
});
