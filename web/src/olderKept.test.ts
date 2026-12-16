import assert from "node:assert/strict";
import { test } from "node:test";
import { withNewestPage, withOlderKept, withOlderPage } from "./olderKept.ts";

const items = (...ids: string[]) => ids.map((id) => ({ id }));
const idsOf = (list: { id: string }[]) => list.map((item) => item.id).join("");

test("older pages stay in front of a refetched newest page", () => {
  assert.equal(idsOf(withOlderKept(items("a", "b", "c", "d"), items("c", "d", "e"))), "abcde");
});

test("a refetch that shows the same page changes nothing", () => {
  assert.equal(idsOf(withOlderKept(items("c", "d"), items("c", "d"))), "cd");
});

test("a page that shares nothing replaces the list", () => {
  assert.equal(idsOf(withOlderKept(items("a", "b"), items("x", "y"))), "xy");
});

test("an empty list stays empty", () => {
  assert.equal(idsOf(withOlderKept(items("a"), [])), "");
});

const pages = (hasOlder: boolean, ...ids: string[]) => ({ items: items(...ids), hasOlder });

test("a refetched newest page keeps the older entries and the answer about even older ones", () => {
  const result = withNewestPage(pages(true, "a", "b", "c"), pages(false, "b", "c", "d"));
  assert.equal(idsOf(result.items), "abcd");
  assert.equal(result.hasOlder, true);
});

test("a refetched newest page that holds everything loaded brings its own answer", () => {
  const result = withNewestPage(pages(true, "b", "c"), pages(false, "b", "c", "d"));
  assert.equal(idsOf(result.items), "bcd");
  assert.equal(result.hasOlder, false);
});

test("the first newest page is taken as it is", () => {
  assert.deepEqual(withNewestPage(null, pages(true, "x")), pages(true, "x"));
});

test("an older page is put in front without repeating what a refetch brought in", () => {
  const result = withOlderPage(pages(true, "c", "d"), pages(false, "a", "b", "c"));
  assert.equal(idsOf(result.items), "abcd");
  assert.equal(result.hasOlder, false);
});
