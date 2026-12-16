// Run with `npm test`.
import assert from "node:assert/strict";
import { test } from "node:test";
import { createBoardRequest, type CreateBoardForm } from "./createBoardRequest.ts";

const blank: CreateBoardForm = { title: "  Roadmap ", teamId: null, visibility: "members", background: "color:#0079bf", templateId: null, keepDueDates: true };

test("a blank board sends its background and no template", () => {
  assert.deepEqual(createBoardRequest(blank), { title: "Roadmap", owner_team_id: null, visibility: "members", background: "color:#0079bf" });
});

test("a copy leaves title and background to the template", () => {
  assert.deepEqual(createBoardRequest({ ...blank, title: "", teamId: "t1", templateId: "b1", keepDueDates: false }), {
    title: "",
    owner_team_id: "t1",
    visibility: "members",
    template_id: "b1",
    keep_due_dates: false,
  });
});
