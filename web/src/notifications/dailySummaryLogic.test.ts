// Run with `npm test`.
import assert from "node:assert/strict";
import { test } from "node:test";
import {
  canSwitchOff,
  dueLabel,
  emptySelectionNote,
  filterBoards,
  hourLabel,
  MAX_BOARDS,
  pickerBoards,
  soonDaysOf,
  summaryState,
  toggleBoard,
  turnOnRequest,
  uses12Hours,
  zoneOffer,
} from "./dailySummaryLogic.ts";
import type { NotificationSettings } from "./types.ts";

const base = {
  daily_summary_available: true,
  daily_summary: false,
  mail_confirmed: true,
  mail_refused: false,
  daily_summary_time_zone: "Europe/Berlin",
  daily_summary_zone_valid: true,
  daily_summary_all_boards: true,
  daily_summary_boards: [],
  daily_summary_overdue: true,
  daily_summary_due: false,
  daily_summary_soon: false,
  daily_summary_changed: false,
  daily_summary_notifications: false,
} as unknown as NotificationSettings;

test("the state follows what the server says", () => {
  assert.equal(summaryState({ ...base, daily_summary_available: false }), "unavailable");
  assert.equal(summaryState({ ...base, daily_summary: true }), "on");
  assert.equal(summaryState({ ...base, mail_confirmed: false }), "unconfirmed");
  assert.equal(summaryState({ ...base, mail_refused: true }), "refused");
  assert.equal(summaryState(base), "off");
});

test("turning it on sends the browser's zone unless a valid one is saved", () => {
  assert.deepEqual(turnOnRequest({ ...base, daily_summary_time_zone: null }, "Asia/Tokyo"), { daily_summary: true, daily_summary_time_zone: "Asia/Tokyo" });
  assert.deepEqual(turnOnRequest(base, "Asia/Tokyo"), { daily_summary: true, daily_summary_time_zone: "Europe/Berlin" });
  // A saved zone the server no longer knows is replaced.
  assert.deepEqual(turnOnRequest({ ...base, daily_summary_zone_valid: false }, "Asia/Tokyo"), { daily_summary: true, daily_summary_time_zone: "Asia/Tokyo" });
});

test("the browser's zone is offered only when it differs from the saved one", () => {
  assert.equal(zoneOffer(base, "Europe/Berlin"), null);
  assert.equal(zoneOffer(base, "Asia/Tokyo"), "Asia/Tokyo");
  assert.equal(zoneOffer({ ...base, daily_summary_time_zone: null }, "Asia/Tokyo"), "Asia/Tokyo");
  assert.equal(zoneOffer(base, ""), null);
});

test("hours read in the 24 and the 12 hour format", () => {
  assert.equal(hourLabel(7, false), "07:00");
  assert.equal(hourLabel(0, false), "00:00");
  assert.equal(hourLabel(23, false), "23:00");
  assert.equal(hourLabel(0, true), "12:00 AM");
  assert.equal(hourLabel(7, true), "7:00 AM");
  assert.equal(hourLabel(12, true), "12:00 PM");
  assert.equal(hourLabel(23, true), "11:00 PM");
  assert.equal(uses12Hours("en-US"), true);
  assert.equal(uses12Hours("de-DE"), false);
});

test("the last section cannot be switched off", () => {
  assert.equal(canSwitchOff(base, "daily_summary_overdue"), false);
  assert.equal(canSwitchOff({ ...base, daily_summary_due: true }, "daily_summary_overdue"), true);
  assert.equal(canSwitchOff(base, "daily_summary_due"), true);
});

test("due today reads due this week for a weekly summary", () => {
  assert.equal(dueLabel("daily"), "Due today");
  assert.equal(dueLabel("weekdays"), "Due today");
  assert.equal(dueLabel("weekly"), "Due this week");
});

test("the board picker searches, stops at the cap and says when nothing is picked", () => {
  const boards = [
    { id: "1", title: "Roadmap" },
    { id: "2", title: "Home" },
  ];
  assert.deepEqual(filterBoards(boards, "  ROAD "), [boards[0]]);
  assert.equal(filterBoards(boards, "").length, 2);
  assert.deepEqual(toggleBoard(["1"], "2"), ["1", "2"]);
  assert.deepEqual(toggleBoard(["1", "2"], "1"), ["2"]);
  const full = Array.from({ length: MAX_BOARDS }, (_, i) => `b${i}`);
  assert.equal(toggleBoard(full, "extra"), full);
  assert.equal(toggleBoard(full, "b0").length, MAX_BOARDS - 1);

  assert.equal(emptySelectionNote(base), "");
  assert.match(emptySelectionNote({ ...base, daily_summary_all_boards: false }), /No board is selected/);
  assert.equal(emptySelectionNote({ ...base, daily_summary_all_boards: false, daily_summary_boards: ["1"] }), "");
});

test("a picked archived board stays in the list, marked", () => {
  const listed = pickerBoards([{ id: "1", title: "Open" }], [{ id: "2", title: "Old" }, { id: "3", title: "Never picked" }], ["2"]);
  assert.deepEqual(listed, [
    { id: "1", title: "Open" },
    { id: "2", title: "Old", archived: true },
  ]);
});

test("the days of the due soon range are taken once typed, never guessed on the way", () => {
  assert.equal(soonDaysOf("7"), 7);
  assert.equal(soonDaysOf("1"), 1);
  assert.equal(soonDaysOf("14"), 14);
  for (const typed of ["", " ", "0", "15", "2.5", "abc", null]) assert.equal(soonDaysOf(typed), null, String(typed));
});
