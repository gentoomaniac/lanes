import assert from "node:assert/strict";
import { beforeEach, test } from "node:test";
import { rememberBoardSlug, rememberedBoardId } from "./rememberedSlugs.ts";

const store = new Map<string, string>();
Object.assign(globalThis, {
  localStorage: {
    getItem: (key: string) => store.get(key) ?? null,
    setItem: (key: string, value: string) => void store.set(key, value),
  },
});

beforeEach(() => store.clear());

test("a remembered slug leads to its board, in any case", () => {
  rememberBoardSlug("u1", "LT", "board-1");
  assert.equal(rememberedBoardId("u1", "lt"), "board-1");
  assert.equal(rememberedBoardId("u1", "OTHER"), undefined);
});

test("the list is kept per user", () => {
  rememberBoardSlug("u1", "LT", "board-1");
  assert.equal(rememberedBoardId("u2", "LT"), undefined);
});

test("a renamed board is remembered by its new slug only", () => {
  rememberBoardSlug("u1", "LT", "board-1");
  rememberBoardSlug("u1", "TASKS", "board-1");
  assert.equal(rememberedBoardId("u1", "LT"), undefined);
  assert.equal(rememberedBoardId("u1", "TASKS"), "board-1");
});

test("a broken list reads as empty", () => {
  store.set("lanes-board-slugs:u1", "{not json");
  assert.equal(rememberedBoardId("u1", "LT"), undefined);
});
