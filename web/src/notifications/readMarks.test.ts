// Run with `npm test`.
import assert from "node:assert/strict";
import { test } from "node:test";
import { markedRead } from "./readMarks.ts";
import type { NotificationEntry } from "./types.ts";

const entries = [1, 2, 3].map((id) => ({ id, is_read: false }) as NotificationEntry);

test("marks the named entries read and leaves the others", () => {
  assert.deepEqual(markedRead(entries, [2]).map((entry) => entry.is_read), [false, true, false]);
});

test("marks everything read", () => {
  assert.ok(markedRead(entries, "all").every((entry) => entry.is_read));
});
