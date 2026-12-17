// Run with `npm test`.
import assert from "node:assert/strict";
import { test } from "node:test";
import type { CardTokenRefs, SearchResult } from "../types.ts";
import { EditRefs } from "./editRefs.ts";

const ID_A = "11111111-1111-4111-8111-111111111111";
const ID_B = "22222222-2222-4222-8222-222222222222";
const GONE = "33333333-3333-4333-8333-333333333333";
const refs: CardTokenRefs = {
  [ID_A]: { number: 42, ref: "LT-42", title: "Plan", board_id: "b" },
  [ID_B]: { number: 7, ref: "LT-7", title: "Ship", board_id: "b" },
  [GONE]: null,
};

test("tokens the reader can resolve show as #LT-42 and go back unchanged", () => {
  const stored = `after #card:${ID_A}, then #card:${ID_B}.`;
  const editRefs = new EditRefs();
  const shown = editRefs.load(stored, refs);
  assert.equal(shown, "after #LT-42, then #LT-7.");
  assert.equal(editRefs.store(shown), stored);
});

test("a hidden or missing token is kept as it is", () => {
  const stored = `see #card:${GONE} and #card:44444444-4444-4444-8444-444444444444`;
  const editRefs = new EditRefs();
  const shown = editRefs.load(stored, refs);
  assert.equal(shown, stored);
  assert.equal(editRefs.store(shown), stored);
});

test("typed references stay text", () => {
  const editRefs = new EditRefs();
  const shown = editRefs.load(`#card:${ID_A}`, refs);
  assert.equal(editRefs.store(`${shown} and typed #XY-1 and #LT-8`), `#card:${ID_A} and typed #XY-1 and #LT-8`);
});

test("a pick of this edit is converted, and only that", () => {
  const editRefs = new EditRefs();
  const picked: SearchResult = { id: ID_B, number: 7, ref: "LT-7", title: "Ship", board_id: "b", board_title: "", list_id: "", list_title: "", labels: [] };
  assert.equal(editRefs.store("before #LT-7"), "before #LT-7");
  const inserted = editRefs.pick(picked);
  assert.equal(inserted, "#LT-7");
  assert.equal(editRefs.store(`before ${inserted} after`), `before #card:${ID_B} after`);
  assert.deepEqual(editRefs.cards(), { [ID_B]: { number: 7, ref: "LT-7", title: "Ship", board_id: "b" } });
});

test("text that was moved around, copied or edited next to a reference still converts", () => {
  const editRefs = new EditRefs();
  editRefs.load(`#card:${ID_A} first\nsecond`, refs);
  const edited = "second\n(#LT-42) and again #LT-42, not #LT-427x\nfirst";
  assert.equal(editRefs.store(edited), `second\n(#card:${ID_A}) and again #card:${ID_A}, not #LT-427x\nfirst`);
});
