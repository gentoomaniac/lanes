import assert from "node:assert/strict";
import { test } from "node:test";
import type { Reaction } from "../types.ts";
import { withReaction } from "./optimistic.ts";

const me = { id: "me", name: "Me" };
const ada = { id: "ada", name: "Ada" };
const thumbs = (...users: { id: string; name: string }[]): Reaction => ({ emoji: "👍", count: users.length, mine: users.some((u) => u.id === "me"), users });

test("a first reaction starts a group, a later one joins it", () => {
  assert.deepEqual(withReaction([], "👍", true, me), [thumbs(me)]);
  assert.deepEqual(withReaction([thumbs(ada)], "👍", true, me), [thumbs(ada, me)]);
  assert.deepEqual(withReaction([thumbs(ada)], "🎉", true, me).map((group) => group.emoji), ["👍", "🎉"]);
});

test("only the first ten are named, but everybody is counted", () => {
  const crowd = Array.from({ length: 10 }, (_, i) => ({ id: `u${i}`, name: `User ${i}` }));
  const full: Reaction = { emoji: "👍", count: 12, mine: false, users: crowd };
  const [joined] = withReaction([full], "👍", true, me);
  assert.equal(joined.count, 13);
  assert.equal(joined.mine, true);
  assert.equal(joined.users.length, 10);
  assert.equal(withReaction([joined], "👍", false, me)[0].count, 12);
});

test("adding twice changes nothing", () => {
  const reactions = [thumbs(me)];
  assert.equal(withReaction(reactions, "👍", true, me), reactions);
});

test("taking back leaves the others and drops an empty group", () => {
  assert.deepEqual(withReaction([thumbs(ada, me)], "👍", false, me), [thumbs(ada)]);
  assert.deepEqual(withReaction([thumbs(me)], "👍", false, me), []);
});

test("taking back what is not mine changes nothing", () => {
  assert.deepEqual(withReaction([thumbs(ada)], "👍", false, me), [thumbs(ada)]);
});
