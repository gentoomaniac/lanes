import assert from "node:assert/strict";
import { test } from "node:test";
import { newestRequestGuard } from "./newestRequest.ts";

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
