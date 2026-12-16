import assert from "node:assert/strict";
import { test } from "node:test";
import { movedSelection } from "./useListSelection.ts";

test("the arrow keys move the highlight and wrap around", () => {
  assert.equal(movedSelection("ArrowDown", 0, 3), 1);
  assert.equal(movedSelection("ArrowDown", 2, 3), 0);
  assert.equal(movedSelection("ArrowUp", 1, 3), 0);
  assert.equal(movedSelection("ArrowUp", 0, 3), 2);
});

test("other keys leave the highlight alone", () => {
  assert.equal(movedSelection("Enter", 0, 3), null);
  assert.equal(movedSelection("a", 0, 3), null);
});
