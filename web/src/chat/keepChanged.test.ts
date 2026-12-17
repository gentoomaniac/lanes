import assert from "node:assert/strict";
import { test } from "node:test";
import { keepChanged } from "./keepChanged.ts";

const message = (id: string, body: string) => ({ id, body });
const bodies = (list: { body: string }[]) => list.map((item) => item.body).join(",");

test("a message changed since the page was requested stays as the list has it", () => {
  const page = [message("a", "old a"), message("b", "old b")];
  const current = [message("a", "old a"), message("b", "new b")];
  assert.equal(bodies(keepChanged(page, current, (id) => id === "b")), "old a,new b");
});

test("unchanged messages come from the page", () => {
  const page = [message("a", "page a")];
  assert.equal(bodies(keepChanged(page, [message("a", "list a")], () => false)), "page a");
});

test("a changed message the list lacks comes from the page", () => {
  assert.equal(bodies(keepChanged([message("a", "page a")], [], () => true)), "page a");
});

test("the order and the messages of the page are kept", () => {
  const page = [message("b", "b"), message("a", "a")];
  assert.equal(bodies(keepChanged(page, [message("c", "c")], () => true)), "b,a");
});
