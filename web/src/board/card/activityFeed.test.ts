import assert from "node:assert/strict";
import { test } from "node:test";
import type { ActivityItem, ActivityPage } from "../../types.ts";
import { olderFeed, refreshedFeed } from "./activityFeed.ts";

const item = (id: string, createdAt: string, kind = "comment"): ActivityItem => ({
  id,
  kind,
  user_id: null,
  user_name: null,
  avatar_color: null,
  avatar_url: null,
  created_at: createdAt,
  body: null,
  edited_at: null,
  data: null,
  attachments: [],
});
const page = (items: ActivityItem[], hasMore: boolean, changesIncluded = true): ActivityPage => ({ items, has_more: hasMore, changes_included: changesIncluded });
const idsOf = (feed: { items: ActivityItem[] }) => feed.items.map((entry) => entry.id).join("");
const feedOf = (items: ActivityItem[], hasOlder = false) => ({ items, hasOlder });

test("older pages stay behind a refetched newest page, deleted ones go", () => {
  const loaded = [item("e", "2026-01-05T00:00:00Z"), item("d", "2026-01-04T00:00:00Z"), item("c", "2026-01-03T00:00:00Z"), item("b", "2026-01-02T00:00:00Z")];
  const fresh = page([item("e", "2026-01-05T00:00:00Z"), item("c", "2026-01-03T00:00:00Z")], true);
  assert.equal(idsOf(refreshedFeed(feedOf(loaded), fresh, true)), "ecb");
});

test("times are compared as instants, not as text (trailing zeros of the fraction are dropped)", () => {
  const loaded = [item("b", "2026-01-01T10:00:00.5Z"), item("a", "2026-01-01T10:00:00.25Z")];
  const fresh = page([item("b", "2026-01-01T10:00:00.5Z")], true);
  assert.equal(idsOf(refreshedFeed(feedOf(loaded), fresh, true)), "ba");
});

test("a newest page that holds everything replaces the feed", () => {
  const loaded = [item("b", "2026-01-02T00:00:00Z"), item("a", "2026-01-01T00:00:00Z")];
  assert.equal(idsOf(refreshedFeed(feedOf(loaded), page([item("b", "2026-01-02T00:00:00Z")], false), true)), "b");
});

test("after losing the right to see changes, loaded changes are dropped", () => {
  const loaded = [item("c", "2026-01-03T00:00:00Z"), item("m", "2026-01-02T00:00:00Z", "card_moved"), item("a", "2026-01-01T00:00:00Z")];
  const comments = page([item("c", "2026-01-03T00:00:00Z")], true, false);
  assert.equal(idsOf(refreshedFeed(feedOf(loaded), comments, true)), "c");
});

test("the first answer takes the page as it is", () => {
  assert.equal(idsOf(refreshedFeed(feedOf([]), page([item("a", "2026-01-01T00:00:00Z")], true), null)), "a");
});

test("an older page is added without repeating items", () => {
  const loaded = [item("c", "2026-01-03T00:00:00Z"), item("b", "2026-01-02T00:00:00Z")];
  assert.equal(idsOf(olderFeed(feedOf(loaded), page([item("b", "2026-01-02T00:00:00Z"), item("a", "2026-01-01T00:00:00Z")], false))), "cba");
});

test("a refetch that keeps older items keeps the answer about even older ones, else it takes the page's", () => {
  const loaded = [item("c", "2026-01-03T00:00:00Z"), item("b", "2026-01-02T00:00:00Z")];
  const fresh = page([item("c", "2026-01-03T00:00:00Z")], true);
  assert.equal(refreshedFeed(feedOf(loaded, false), fresh, true).hasOlder, false);
  assert.equal(refreshedFeed(feedOf(loaded, true), fresh, true).hasOlder, true);
  assert.equal(refreshedFeed(feedOf([]), fresh, null).hasOlder, true);
});

test("an older page brings its own answer", () => {
  assert.equal(olderFeed(feedOf([item("b", "2026-01-02T00:00:00Z")], true), page([item("a", "2026-01-01T00:00:00Z")], false)).hasOlder, false);
});
