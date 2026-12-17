import assert from "node:assert/strict";
import { test } from "node:test";
import { withArrived, withReplaced } from "./withArrived.ts";

const message = (id: string, body = id) => ({ id, body });
const ids = (list: { id: string }[]) => list.map((item) => item.id).join("");

test("a message that arrived while the page was fetched follows the page", () => {
  assert.equal(ids(withArrived([message("a"), message("b")], [message("a"), message("z")], [message("z")])), "abz");
});

test("arrived messages keep their arrival order, whatever their ids", () => {
  assert.equal(ids(withArrived([message("m")], [], [message("z"), message("c")])), "mzc");
});

test("an arrived message the page holds is not repeated", () => {
  assert.equal(ids(withArrived([message("a"), message("b")], [], [message("b")])), "ab");
});

test("an arrived message takes the data the list has of it now", () => {
  const result = withArrived([message("a")], [message("z", "edited")], [message("z", "first")]);
  assert.equal(result[1].body, "edited");
});

test("messages the page no longer holds are not brought back", () => {
  assert.equal(ids(withArrived([message("b")], [message("a"), message("b")], [])), "b");
});

test("a message that arrived twice is listed once, at its first arrival, with the last copy", () => {
  const result = withArrived([message("a")], [], [message("z", "sent"), message("y"), message("z", "event")]);
  assert.equal(ids(result), "azy");
  assert.equal(result[1].body, "event");
});

test("an arrived message in the list but not in the page follows the page", () => {
  assert.equal(ids(withArrived([message("c")], [message("a"), message("b"), message("c"), message("z")], [message("z")])), "cz");
});

test("replacements take the place of the messages with their ids and are not added", () => {
  const result = withReplaced([message("a", "old"), message("b")], [message("a", "first"), message("a", "edited"), message("z")]);
  assert.deepEqual(result, [message("a", "edited"), message("b")]);
});
