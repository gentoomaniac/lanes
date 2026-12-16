import assert from "node:assert/strict";
import { test } from "node:test";
import { withOlderKept } from "./olderKept.ts";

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
