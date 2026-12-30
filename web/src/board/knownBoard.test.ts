import assert from "node:assert/strict";
import { test } from "node:test";
import { knownBoardId, toKnownBoard } from "./knownBoard.ts";

test("the id of an address change is trusted for the slug it names, in any case", () => {
  const state = { boardId: "b1", boardSlug: "LT" };
  assert.equal(knownBoardId("lt", state, null), "b1");
  assert.equal(knownBoardId("OTHER", state, null), undefined);
});

test("an address of the same board needs no new lookup", () => {
  assert.equal(knownBoardId("LT", null, toKnownBoard("LT", "b1")), "b1");
  assert.equal(knownBoardId("lt", undefined, toKnownBoard("LT", "b1")), "b1");
});

test("another slug is looked up again", () => {
  assert.equal(knownBoardId("TASKS", null, toKnownBoard("LT", "b1")), undefined);
});

test("a hint of another slug does not hide the one known before", () => {
  assert.equal(knownBoardId("LT", { boardId: "b2", boardSlug: "OTHER" }, toKnownBoard("LT", "b1")), "b1");
});
