// Run with `npm test`.
import assert from "node:assert/strict";
import { test } from "node:test";
import { automationRequest, emptyAction, isComplete } from "./listAutomationRequest.ts";

test("the request carries the field of each kind and nothing else", () => {
  // The dialog keeps what was picked before the kind of a row changed; the server refuses it.
  const request = automationRequest([
    { kind: "move", list_id: "done", label_id: "old", days: 3 },
    { kind: "set_due", days: 2, marker: "✅" },
    { kind: "archive", list_id: "done" },
    { kind: "set_marker", marker: "✅" },
  ]);
  assert.deepEqual(request, {
    actions: [{ kind: "move", list_id: "done", placement: "bottom" }, { kind: "set_due", days: 2 }, { kind: "archive" }, { kind: "set_marker", marker: "✅" }],
  });
});

test("only a move or copy carries its placement, and a new one starts at the bottom", () => {
  const request = automationRequest([
    { kind: "move", list_id: "done", placement: "top" },
    { kind: "copy", list_id: "done" },
    { kind: "add_label", label_id: "urgent", placement: "top" },
  ]);
  assert.deepEqual(request.actions, [
    { kind: "move", list_id: "done", placement: "top" },
    { kind: "copy", list_id: "done", placement: "bottom" },
    { kind: "add_label", label_id: "urgent" },
  ]);
  assert.equal(emptyAction("copy").placement, "bottom");
  assert.equal(emptyAction("archive").placement, undefined);
});

test("an action is complete when it has its parameter", () => {
  assert.equal(isComplete(emptyAction("move")), false);
  assert.equal(isComplete({ kind: "move", list_id: "done" }), true);
  assert.equal(isComplete(emptyAction("clear_due")), true);
  assert.equal(isComplete(emptyAction("set_marker")), false);
  assert.equal(isComplete(emptyAction("add_member")), false);
});

test("days are a whole number from 0 to 365", () => {
  assert.equal(isComplete({ kind: "set_due", days: 0 }), true);
  assert.equal(isComplete({ kind: "set_due", days: 365 }), true);
  assert.equal(isComplete({ kind: "set_due", days: 366 }), false);
  assert.equal(isComplete({ kind: "set_due", days: -1 }), false);
  assert.equal(isComplete({ kind: "set_due", days: 1.5 }), false);
  assert.equal(isComplete({ kind: "set_due" }), false);
});
