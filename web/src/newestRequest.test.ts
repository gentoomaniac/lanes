import assert from "node:assert/strict";
import { test } from "node:test";
import { newestRequestGuard, newestRequestPerKeyGuard } from "./newestRequest.ts";

test("only the newest request is current", () => {
  const begin = newestRequestGuard();
  const first = begin();
  assert.equal(first(), true);
  const second = begin();
  assert.equal(first(), false);
  assert.equal(second(), true);
});

test("guards are independent", () => {
  const board = newestRequestGuard();
  const card = newestRequestGuard();
  const boardRequest = board();
  card();
  assert.equal(boardRequest(), true);
});

test("a newer request outdates older ones of its key only", () => {
  const begin = newestRequestPerKeyGuard();
  const firstOfA = begin("a");
  const firstOfB = begin("b");
  const secondOfA = begin("a");
  assert.equal(firstOfA(), false);
  assert.equal(secondOfA(), true);
  assert.equal(firstOfB(), true);
});
