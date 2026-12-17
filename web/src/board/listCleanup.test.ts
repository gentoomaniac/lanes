// Run with `npm test`.
import assert from "node:assert/strict";
import { test } from "node:test";
import type { ListCleanup } from "../types.ts";
import {
  automationMarkTitle,
  cleanupDaysOf,
  cleanupFlags,
  cleanupPreviewPath,
  cleanupRequest,
  cleanupSignature,
  hasAutomationMark,
  isSaveConfirmed,
  previewText,
  saveQuestion,
} from "./listCleanup.ts";

const cleanup: ListCleanup = {
  condition: "in_list",
  days: 30,
  action: "archive",
  created_by: { id: "anna", name: "Anna", avatar_color: "red", avatar_url: null, bot: false },
  updated_by: { id: "anna", name: "Anna", avatar_color: "red", avatar_url: null, bot: false },
  paused: false,
};

test("the field holds a whole number of days from 1 to 365, else nothing is saved", () => {
  assert.equal(cleanupDaysOf("1"), 1);
  assert.equal(cleanupDaysOf(" 365 "), 365);
  for (const text of ["", "0", "366", "-1", "1.5", "1e2", "ten"]) assert.equal(cleanupDaysOf(text), null, text);
});

test("the requests carry only the days", () => {
  assert.deepEqual(cleanupRequest(7), { days: 7 });
  assert.equal(cleanupPreviewPath("list-1", 7), "/lists/list-1/cleanup/preview?days=7");
});

test("the preview says how many cards would go, in the singular too", () => {
  assert.equal(previewText(0), "0 cards would be archived right away");
  assert.equal(previewText(1), "1 card would be archived right away");
  assert.equal(previewText(12), "12 cards would be archived right away");
});

test("somebody else's change shows in the signature, a refetch of our own does not", () => {
  assert.equal(cleanupSignature(cleanup), cleanupSignature({ ...cleanup, paused: true }));
  assert.notEqual(cleanupSignature(cleanup), cleanupSignature({ ...cleanup, days: 31 }));
  assert.notEqual(cleanupSignature(cleanup), cleanupSignature({ ...cleanup, updated_by: { ...cleanup.updated_by, id: "bob" } }));
  assert.notEqual(cleanupSignature(cleanup), cleanupSignature(null));
});

test("the list's flags follow the clean-up", () => {
  assert.deepEqual(cleanupFlags(cleanup), { cleanup_days: 30, cleanup_paused: false });
  assert.deepEqual(cleanupFlags({ ...cleanup, paused: true }), { cleanup_days: 30, cleanup_paused: true });
  assert.deepEqual(cleanupFlags(null), { cleanup_days: null, cleanup_paused: false });
});

test("the bolt shows for a rule or a clean-up and its title says which", () => {
  assert.equal(hasAutomationMark({}), false);
  assert.equal(hasAutomationMark({ cleanup_days: null }), false);
  assert.equal(hasAutomationMark({ has_automation: true }), true);
  assert.equal(hasAutomationMark({ cleanup_days: 7 }), true);
  assert.equal(automationMarkTitle({ has_automation: true }), "Automation: runs when a card is added");
  assert.equal(automationMarkTitle({ cleanup_days: 1 }), "Automation: archives cards after 1 day in the list");
  assert.equal(
    automationMarkTitle({ has_automation: true, cleanup_days: 30 }),
    "Automation: runs when a card is added; archives cards after 30 days in the list",
  );
  const paused = "Automation: paused, the person who set it up can no longer edit this board";
  assert.equal(automationMarkTitle({ cleanup_days: 30, cleanup_paused: true }), paused);
  assert.equal(automationMarkTitle({ has_automation: true, automation_paused: true, cleanup_days: 30 }), paused);
});

test("saving asks first only when cards would be archived right away", () => {
  assert.equal(saveQuestion(0, 30), null);
  assert.equal(saveQuestion(37, 30)?.message, "Archive 37 cards right away and keep cleaning this list after 30 days? Archived cards can be restored.");
  assert.equal(saveQuestion(1, 1)?.message, "Archive 1 card right away and keep cleaning this list after 1 day? Archived cards can be restored.");
});

test("saving asks with the count of now and stops when the question is declined", async () => {
  const asked: string[] = [];
  const answer = (isYes: boolean) => async (question: { message: string }) => {
    asked.push(question.message);
    return isYes;
  };
  assert.equal(await isSaveConfirmed(async () => 0, 30, answer(false)), true);
  assert.deepEqual(asked, []);
  assert.equal(await isSaveConfirmed(async () => 5, 30, answer(true)), true);
  assert.equal(await isSaveConfirmed(async () => 5, 30, answer(false)), false);
  assert.equal(asked.length, 2);
  // Each call asks the server again: a count that changed since the last one changes the question.
  let count = 0;
  const fetchCount = async () => count++;
  assert.equal(await isSaveConfirmed(fetchCount, 30, answer(false)), true);
  assert.equal(await isSaveConfirmed(fetchCount, 30, answer(false)), false);
  assert.match(asked.at(-1) ?? "", /^Archive 1 card right away/);
});
