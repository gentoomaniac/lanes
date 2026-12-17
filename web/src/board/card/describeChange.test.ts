import assert from "node:assert/strict";
import { test } from "node:test";
import type { BoardMember, Label, List } from "../../types.ts";
import { describeChange } from "./describeChange.ts";

const view = {
  lists: [
    { id: "todo", title: "To do" },
    { id: "done", title: "Done" },
  ] as List[],
  members: [{ user_id: "bob", name: "Bob" }] as BoardMember[],
  labels: [{ id: "urgent", name: "Urgent", color: "red" }] as Label[],
};

test("a run lists its steps in order and says why a step was skipped", () => {
  const run = {
    kind: "automation_ran",
    user_id: "anna",
    data: {
      list_id: "todo",
      steps: [
        { kind: "add_label", label_id: "urgent" },
        { kind: "set_due", days: 3 },
        { kind: "add_member", user_id: "bob", skipped: "not a member of this board" },
        { kind: "set_marker", marker: "✅" },
        { kind: "move", list_id: "done" },
      ],
    },
  };
  assert.equal(
    describeChange(run, view),
    'ran the automation of "To do": added the label "Urgent", set the due date to 3 days from now, added Bob (skipped: not a member of this board), set the marker ✅, moved the card to "Done"',
  );
});

test("a member who was added by an automation says so", () => {
  const added = { kind: "card_member_added", user_id: "anna", data: { user_id: "bob", automation_list_id: "todo" } };
  assert.equal(describeChange(added, view), 'added Bob to this card (automation of "To do")');
});

test("a card from an inbox says so, and the lists of the inbox are not on the board", () => {
  const arrived = { kind: "card_added_from_inbox", user_id: "anna", data: { list_id: "todo" } };
  assert.equal(describeChange(arrived, view), "added this card to To do from their inbox");
  assert.equal(describeChange(arrived, null), "added this card from their inbox");
  const created = { kind: "card_created", user_id: "anna", data: { list_id: "the-inbox-list" } };
  assert.equal(describeChange(created, view), "added this card to another list");
});

test("a run without a board at hand does not name lists", () => {
  assert.equal(describeChange({ kind: "automation_ran", user_id: "anna", data: { list_id: "todo", steps: [] } }, null), "ran an automation");
});
