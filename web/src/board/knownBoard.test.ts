import assert from "node:assert/strict";
import { test } from "node:test";
import { isBoardResolved, knownBoardId, toKnownBoard } from "./knownBoard.ts";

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

test("an address the app made itself needs no lookup of where its card is", () => {
  const id = "11111111-1111-4111-8111-111111111111";
  assert.equal(isBoardResolved(id, { boardId: id }), true);
  assert.equal(isBoardResolved(id, { boardId: "22222222-2222-4222-8222-222222222222" }), false);
  assert.equal(isBoardResolved(id, null), false);
  assert.equal(isBoardResolved("LT", { boardId: "b1", boardSlug: "LT" }), true);
  assert.equal(isBoardResolved("LT", { boardId: "b1", boardSlug: "SL" }), false);
});

test("a hint of another slug does not hide the one known before", () => {
  assert.equal(knownBoardId("LT", { boardId: "b2", boardSlug: "OTHER" }, toKnownBoard("LT", "b1")), "b1");
});
