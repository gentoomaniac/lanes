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

test("a mark outdates no request and tells whether one began since", () => {
  const begin = newestRequestGuard();
  const earlier = begin();
  const mark = begin.mark();
  assert.equal(earlier(), true);
  assert.equal(mark(), true);
  const later = begin();
  assert.equal(mark(), false);
  assert.equal(later(), true);
  assert.equal(earlier(), false);
});

test("a mark of a key follows the requests of that key only", () => {
  const begin = newestRequestPerKeyGuard();
  const markOfA = begin.mark("a");
  begin("b");
  assert.equal(markOfA(), true);
  begin("a");
  assert.equal(markOfA(), false);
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

test("since tells per key whether a request began after it was noted", () => {
  const begin = newestRequestPerKeyGuard();
  begin("a");
  const hasBegunSince = begin.since();
  assert.equal(hasBegunSince("a"), false);
  begin("b");
  assert.equal(hasBegunSince("b"), true);
  assert.equal(hasBegunSince("a"), false);
  begin("a");
  assert.equal(hasBegunSince("a"), true);
});
