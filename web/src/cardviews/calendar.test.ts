// Run with `npm test`.
import assert from "node:assert/strict";
import { test } from "node:test";
import { dayKey, monthDays, moveToDay, rangeOf, weekDays } from "./calendar.ts";

const MONDAY = 1;
const SUNDAY = 0;

test("a month grid covers whole weeks from the one with the 1st to the one with the last day", () => {
  // May 2030 starts on a Wednesday and ends on a Friday.
  const monday = monthDays(new Date(2030, 4, 15), MONDAY);
  assert.equal(dayKey(monday[0]), "2030-04-29");
  assert.equal(dayKey(monday[monday.length - 1]), "2030-06-02");
  assert.equal(monday.length % 7, 0);
  const sunday = monthDays(new Date(2030, 4, 15), SUNDAY);
  assert.equal(dayKey(sunday[0]), "2030-04-28");
  assert.equal(dayKey(sunday[sunday.length - 1]), "2030-06-01");
});

test("a week starts on the locale's first day", () => {
  assert.deepEqual(weekDays(new Date(2030, 4, 9), MONDAY).map(dayKey).slice(0, 2), ["2030-05-06", "2030-05-07"]);
  assert.equal(dayKey(weekDays(new Date(2030, 4, 5), SUNDAY)[0]), "2030-05-05");
});

test("a card dropped on another day keeps its time of day", () => {
  const due = new Date(2030, 4, 9, 17, 30).toISOString();
  const moved = new Date(moveToDay(due, new Date(2030, 4, 20)));
  assert.deepEqual([moved.getMonth(), moved.getDate(), moved.getHours(), moved.getMinutes()], [4, 20, 17, 30]);
});

test("the range of the shown days ends at the midnight after the last one", () => {
  const { from, to } = rangeOf(weekDays(new Date(2030, 4, 9), MONDAY));
  assert.equal(from, new Date(2030, 4, 6).toISOString());
  assert.equal(to, new Date(2030, 4, 13).toISOString());
});
