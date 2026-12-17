import assert from "node:assert/strict";
import { test } from "node:test";
import { isShortening } from "./auditRetention.ts";

test("keeping for ever or longer is no shortening", () => {
  assert.equal(isShortening(100, 0), false);
  assert.equal(isShortening(100, 100), false);
  assert.equal(isShortening(100, 400), false);
  assert.equal(isShortening(0, 0), false);
});

test("anything shorter is, and so is every number once it is kept for ever", () => {
  assert.equal(isShortening(100, 99), true);
  assert.equal(isShortening(100, 1), true);
  assert.equal(isShortening(0, 3650), true);
});
