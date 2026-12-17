import assert from "node:assert/strict";
import { test } from "node:test";
import type { BoardMember, Label, List } from "../../types.ts";
import { automationActorLabel, automationAuthorsMeta, describeChange } from "./describeChange.ts";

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

test("the summary of a clean-up and a card it archived say which clean-up and how long", () => {
  const summary = { kind: "automation_ran", user_id: "anna", data: { list_id: "done", cleanup: { days: 30 }, archived: 3 } };
  assert.equal(describeChange(summary, view), 'ran the clean-up of "Done": archived 3 cards that had been in it for 30 days');
  const one = { kind: "automation_ran", user_id: "anna", data: { list_id: "done", cleanup: { days: 1 }, archived: 1 } };
  assert.equal(describeChange(one, view), 'ran the clean-up of "Done": archived 1 card that had been in it for 1 day');
  const archived = { kind: "card_archived", user_id: "anna", data: { automation_list_id: "done", days: 30 } };
  assert.equal(describeChange(archived, view), 'archived this card (clean-up of "Done", after 30 days)');
  assert.equal(describeChange({ kind: "card_archived", user_id: "anna", data: {} }, view), "archived this card");
});

test("the entries of a team's automation read without a second mention of the list, and name who set it up", () => {
  const data = { automation_list_id: "todo", to_list_id: "done", from_list_id: "todo", user_id: "bob", set_up_by: { id: "a", name: "Anna" }, changed_by: { id: "b", name: "Ben" } };
  assert.equal(describeChange({ kind: "card_member_added", user_id: null, data }, view), "added Bob to this card");
  assert.equal(describeChange({ kind: "card_member_added", user_id: "anna", data }, view), 'added Bob to this card (automation of "To do")');
  assert.equal(automationAuthorsMeta({ user_id: null, data }), "set up by Anna, last changed by Ben");
  const same = { ...data, changed_by: { id: "a", name: "Anna" } };
  assert.equal(automationAuthorsMeta({ user_id: null, data: same }), "set up by Anna");
  assert.equal(automationAuthorsMeta({ user_id: "anna", data }), null);
  assert.equal(automationAuthorsMeta({ user_id: null, data: { automation_list_id: "todo" } }), null);
});

test("a change of the automation of a list is told by who made it", () => {
  const changed = { kind: "automation_changed", user_id: "anna", data: { list_id: "todo", rule_id: "r1", removed: false } };
  assert.equal(describeChange(changed, view), 'changed the automation of "To do"');
  assert.equal(describeChange({ ...changed, data: { list_id: "done", cleanup: true, removed: true } }, view), 'removed the clean-up of "Done"');
});

test("a change with no user that names a list is the automation of that list", () => {
  const entry = { user_id: null, data: { automation_list_id: "todo" } };
  assert.equal(automationActorLabel(entry, view), "Automation (list «To do»)");
  // A list that is not on the board's view, or no view at all: the name stays general.
  assert.equal(automationActorLabel({ user_id: null, data: { automation_list_id: "gone" } }, view), "Automation");
  assert.equal(automationActorLabel(entry, null), "Automation");
  // A person's change, and a change with no user that is no automation's.
  assert.equal(automationActorLabel({ user_id: "anna", data: { automation_list_id: "todo" } }, view), null);
  assert.equal(automationActorLabel({ user_id: null, data: { list_id: "todo" } }, view), null);
});
