// Run with `npm test`.
import assert from "node:assert/strict";
import { test } from "node:test";
import { sortCards } from "./tableSort.ts";
import type { ViewCard } from "./viewCard.ts";

const card = (title: string, fields: Partial<ViewCard> = {}): ViewCard => ({
  id: title,
  boardId: "b",
  boardTitle: "Board",
  listTitle: "List",
  title,
  number: 1,
  ref: "B-1",
  dueAt: null,
  dueComplete: false,
  isDone: false,
  labels: [],
  members: [],
  checklistTotal: 0,
  checklistDone: 0,
  updatedAt: "2030-01-01T00:00:00Z",
  canEdit: true,
  ...fields,
});

const titles = (cards: ViewCard[]) => cards.map((c) => c.title);

test("cards without a due date sort last in both directions", () => {
  const cards = [card("none"), card("late", { dueAt: "2030-02-01T00:00:00Z" }), card("early", { dueAt: "2030-01-01T00:00:00Z" })];
  assert.deepEqual(titles(sortCards(cards, "due", "asc")), ["early", "late", "none"]);
  assert.deepEqual(titles(sortCards(cards, "due", "desc")), ["late", "early", "none"]);
});

test("card numbers sort as numbers, not as text", () => {
  const cards = [card("ten", { number: 10 }), card("two", { number: 2 }), card("one", { number: 1 })];
  assert.deepEqual(titles(sortCards(cards, "number", "asc")), ["one", "two", "ten"]);
  assert.deepEqual(titles(sortCards(cards, "number", "desc")), ["ten", "two", "one"]);
});

test("titles sort without regard to case, and ties fall back to the title", () => {
  const cards = [card("beta"), card("Alpha"), card("gamma", { listTitle: "A" }), card("delta", { listTitle: "A" })];
  assert.deepEqual(titles(sortCards(cards, "title", "asc")), ["Alpha", "beta", "delta", "gamma"]);
  assert.deepEqual(titles(sortCards(cards, "list", "asc")), ["delta", "gamma", "Alpha", "beta"]);
});

test("cards without a last-change date (old offline copies) sort last", () => {
  const cards = [card("old", { updatedAt: null }), card("new", { updatedAt: "2030-02-01T00:00:00Z" })];
  assert.deepEqual(titles(sortCards(cards, "updated", "desc")), ["new", "old"]);
  assert.deepEqual(titles(sortCards(cards, "updated", "asc")), ["new", "old"]);
});

test("checklist progress sorts by the share done", () => {
  const cards = [card("half", { checklistTotal: 4, checklistDone: 2 }), card("all", { checklistTotal: 1, checklistDone: 1 }), card("no list")];
  assert.deepEqual(titles(sortCards(cards, "checklist", "desc")), ["all", "half", "no list"]);
});
