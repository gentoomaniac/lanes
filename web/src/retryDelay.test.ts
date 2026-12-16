import assert from "node:assert/strict";
import { test } from "node:test";
import { retryDelayMs } from "./retryDelay.ts";

test("the pause doubles from two seconds and stops at thirty", () => {
  assert.deepEqual([0, 1, 2, 3, 4, 5, 50].map(retryDelayMs), [2000, 4000, 8000, 16000, 30000, 30000, 30000]);
});
