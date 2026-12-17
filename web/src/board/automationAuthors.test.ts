import assert from "node:assert/strict";
import { test } from "node:test";
import type { AutomationPerson, Board, BoardTeam, List } from "../types.ts";
import { authorsLine, automationOwnerOf, cleanupArchiverLabel, pausedLine } from "./automationAuthors.ts";

const person = (id: string, name: string): AutomationPerson => ({ id, name, avatar_color: "", avatar_url: null, bot: false });
const anna = person("a", "Anna");
const ben = person("b", "Ben");
const members = new Set(["a", "b"]);
const personal = { isTeam: false } as const;
const team = { isTeam: true, teamName: "Platform" } as const;

test("on a personal board the line names the first saver, the last one only when it differs, and whose rights it runs with", () => {
  assert.equal(authorsLine(anna, anna, personal, members), "Set up by Anna. It runs with Anna's rights.");
  assert.equal(authorsLine(anna, ben, personal, members), "Set up by Anna, last changed by Ben. It runs with Ben's rights.");
});

test("on a team board the line says it belongs to the team and flags authors who are not on the board", () => {
  assert.equal(authorsLine(anna, ben, team, members), "Set up by Anna, last changed by Ben. This automation belongs to the team «Platform» and keeps running when people leave.");
  assert.equal(authorsLine(anna, anna, team, members), "Set up by Anna. This automation belongs to the team «Platform» and keeps running when people leave.");
  assert.equal(
    authorsLine(anna, ben, team, new Set(["b"])),
    "Set up by Anna (no longer on this board), last changed by Ben. This automation belongs to the team «Platform» and keeps running when people leave.",
  );
  assert.equal(authorsLine(anna, anna, { isTeam: true, teamName: null }, members), "Set up by Anna. This automation belongs to the team and keeps running when people leave.");
  // A personal rule is paused by its saver's rights, so the note would add nothing there.
  assert.equal(authorsLine(anna, anna, personal, new Set()), "Set up by Anna. It runs with Anna's rights.");
});

test("the owner is the board's team, named from the view's teams when it has it", () => {
  const view = (ownerTeam: string | null, teams: BoardTeam[]) => ({ board: { owner_team_id: ownerTeam } as Board, teams });
  assert.deepEqual(automationOwnerOf(view(null, [])), { isTeam: false });
  assert.deepEqual(automationOwnerOf(view("t1", [{ team_id: "t1", name: "Platform", role: "editor", source: "owner" }])), { isTeam: true, teamName: "Platform" });
  assert.deepEqual(automationOwnerOf(view("t1", [])), { isTeam: true, teamName: null });
});

test("a paused row says why: the saver's rights on a personal board, the review on a team board", () => {
  assert.equal(pausedLine("rule", { paused: false }, anna), null);
  assert.equal(pausedLine("rule", { paused: true, paused_reason: "inactive" }, anna), "Anna is deactivated, so this rule does not run. Saving makes it run as you.");
  assert.equal(pausedLine("clean-up", { paused: true, paused_reason: "not_editor" }, anna), "Anna can no longer edit this board, so this clean-up does not run. Saving makes it run as you.");
  assert.equal(pausedLine("rule", { paused: true, paused_reason: "needs_review" }, anna), "Paused when automation became the team's: save it to start it again.");
});

test("the archive lane names the clean-up that archived a card, and nothing for a card archived by a person", () => {
  const lists = [{ id: "done", title: "Done" }] as List[];
  assert.equal(cleanupArchiverLabel(null, { lists }), null);
  assert.equal(cleanupArchiverLabel("done", { lists }), "Clean-up of «Done»");
  assert.equal(cleanupArchiverLabel("gone", { lists }), "Clean-up");
});
