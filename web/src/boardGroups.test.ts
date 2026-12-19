import assert from "node:assert/strict";
import { test } from "node:test";
import { boardsOfGroups } from "./boardGroups.ts";
import type { Board, BoardGroups } from "./types.ts";

const board = (id: string) => ({ id, title: id }) as Board;

test("the groups of GET /boards become one list, each board once", () => {
  const groups = {
    personal: [board("mine")],
    teams: [{ team: { id: "t" }, boards: [board("team"), board("shared")] }],
    shared: [board("shared")],
    starred: [board("mine")],
    recent: [board("team")],
    templates: [board("template")],
  } as unknown as BoardGroups;
  assert.deepEqual(
    boardsOfGroups(groups).map((b) => b.id),
    ["mine", "team", "shared", "template"],
  );
});
