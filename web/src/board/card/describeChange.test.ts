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

test("a move between boards names the boards a reader can read and says 'another board' for the others", () => {
  const both = {
    from_board_id: "b1",
    from_slug: "LT",
    from_board_title: "Lanes",
    from_ref: "LT-149",
    to_board_id: "b2",
    to_slug: "SL",
    to_board_title: "Side",
    to_ref: "SL-123",
  };
  const moved = (data: Record<string, unknown>) => ({ kind: "card_moved_board", user_id: "anna", data });
  assert.equal(describeChange(moved(both), view), "moved this card from LT-149 (Lanes) to SL-123 (Side)");
  assert.equal(
    describeChange(moved({ to_board_id: "b2", to_slug: "SL", to_board_title: "Side", to_ref: "SL-123" }), view, "a card"),
    "moved a card from another board to SL-123 (Side)",
  );
  assert.equal(describeChange(moved({}), view), "moved this card from another board to another board");
});

test("a move says what it could not take along", () => {
  const data = {
    to_board_title: "Side",
    to_ref: "SL-123",
    from_board_title: "Lanes",
    from_ref: "LT-149",
    labels_dropped: [{ name: "Bug", color: "red" }],
    members_removed: [{ id: "u1", name: "Bob" }],
    watchers_removed: [{ id: "u2", name: "Cy" }],
    links_dropped: [{ name: "blocks", direction: "outward", ref: "LT-7" }, { name: "relates to", direction: "inward" }],
  };
  assert.equal(
    describeChange({ kind: "card_moved_board", user_id: "anna", data }, view),
    "moved this card from LT-149 (Lanes) to SL-123 (Side) (labels not carried over: Bug; removed from the card: Bob, Cy; links not carried over: blocks LT-7, relates to)",
  );
});

test("the board a card left learns that it left, and where only when it may read that board", () => {
  const left = (data: Record<string, unknown>) => ({ kind: "card_left_board", user_id: "anna", data });
  assert.equal(describeChange(left({ number: 149, ref: "LT-149", title: "Fix it" }), view, "a card"), "moved LT-149 to another board");
  assert.equal(describeChange(left({ ref: "LT-149", to_board_title: "Side" }), view, "a card"), "moved LT-149 to Side");
  assert.equal(describeChange(left({}), view, "a card"), "moved a card to another board");
});

test("a list change names the list as it was written, not as it is now", () => {
  const entry = (kind: string, data: Record<string, unknown>) => ({ kind, user_id: "anna", data });
  assert.equal(describeChange(entry("list_renamed", { from: "Doing", to: "In progress" }), view, "a card"), 'renamed the list "Doing" to "In progress"');
  assert.equal(describeChange(entry("list_archived", { title: "Old" }), view, "a card"), 'archived the list "Old"');
  assert.equal(describeChange(entry("list_restored", { title: "Old" }), view, "a card"), 'restored the list "Old"');
  assert.equal(describeChange(entry("list_done_changed", { title: "Shipped", is_done: true }), view, "a card"), 'marked the list "Shipped" as a done list');
  assert.equal(describeChange(entry("list_done_changed", { title: "Shipped", is_done: false }), view, "a card"), 'unmarked the list "Shipped" as a done list');
  assert.equal(describeChange(entry("list_moved", { title: "Doing", to_index: 0 }), view, "a card"), 'moved the list "Doing" to the first place');
  assert.equal(describeChange(entry("list_moved", { title: "Doing", to_index: 2 }), view, "a card"), 'moved the list "Doing" to place 3');
  assert.equal(describeChange(entry("list_deleted", { title: "Backlog", cards: 1 }), view, "a card"), 'deleted the list "Backlog" with 1 card');
  assert.equal(describeChange(entry("list_deleted", { title: "Backlog", cards: 4 }), view, "a card"), 'deleted the list "Backlog" with 4 cards');
  assert.equal(describeChange(entry("list_deleted", { title: "Backlog", cards: 0 }), view, "a card"), 'deleted the empty list "Backlog"');
});

test("a deleted card is named by the title the entry kept, and an automation of a list that is gone by the title it had", () => {
  const entry = (kind: string, data: Record<string, unknown>) => ({ kind, user_id: "anna", data });
  assert.equal(describeChange(entry("card_deleted", { number: 149, title: "Fix login", list_id: "todo" }), view, "a card"), 'deleted the card "Fix login"');
  assert.equal(describeChange(entry("automation_changed", { list_id: "gone", list_title: "Old list", removed: true }), view), 'removed the automation of "Old list"');
  assert.equal(describeChange(entry("automation_changed", { list_id: "todo", list_title: "Old name", cleanup: true }), view), 'changed the clean-up of "To do"');
  assert.equal(describeChange(entry("automation_changed", { list_id: "gone", removed: true }), view), 'removed the automation of "another list"');
});

test("what an instance admin did to the board and where it came from is worded", () => {
  const entry = (kind: string, data: Record<string, unknown>) => ({ kind, user_id: "root", data });
  assert.equal(describeChange(entry("admin_joined", {}), view), "joined the board as an instance admin");
  assert.equal(describeChange(entry("admin_transferred", { from: "a", to: "b" }), view), "transferred the board as an instance admin");
  assert.equal(describeChange(entry("admin_visibility", { from: "members", to: "world" }), view), "changed the board's visibility from members to world as an instance admin");
  assert.equal(describeChange(entry("board_imported", {}), view), "imported this board from Trello");
});

test("a change of the board's settings and labels says what it was and what it is", () => {
  const entry = (kind: string, data: Record<string, unknown>) => ({ kind, user_id: "anna", data });
  assert.equal(describeChange(entry("board_renamed", { from: "Work", to: "Plan" }), view), 'renamed the board from "Work" to "Plan"');
  assert.equal(describeChange(entry("board_visibility_changed", { from: "members", to: "world" }), view), "changed the board's visibility from members to world");
  const switches = (editors: boolean, viewers: boolean, readers: boolean) => ({ editors, viewers, readers });
  assert.equal(
    describeChange(entry("board_activity_visibility_changed", { from: switches(true, false, false), to: switches(true, true, false) }), view),
    "changed who sees the board's activity: viewers now see it",
  );
  assert.equal(
    describeChange(entry("board_activity_visibility_changed", { from: switches(true, true, true), to: switches(false, true, false) }), view),
    "changed who sees the board's activity: editors and readers no longer see it",
  );
  assert.equal(describeChange(entry("board_archived", {}), view), "archived the board");
  assert.equal(describeChange(entry("board_restored", {}), view), "restored the board");
  assert.equal(describeChange(entry("label_created", { label_id: "urgent", name: "Urgent", color: "red" }), view), 'created the label "Urgent"');
  assert.equal(describeChange(entry("label_created", { label_id: "x", name: "", color: "red" }), view), "created a red label without a name");
  assert.equal(describeChange(entry("label_changed", { label_id: "urgent", name: "Soon", from: { name: "Urgent" }, to: { name: "Soon" } }), view), 'renamed the label "Urgent" to "Soon"');
  assert.equal(describeChange(entry("label_changed", { label_id: "urgent", name: "Urgent", from: { color: "red" }, to: { color: "blue" } }), view), 'changed the color of the label "Urgent" from red to blue');
  assert.equal(
    describeChange(entry("label_changed", { label_id: "urgent", name: "Soon", from: { name: "Urgent", color: "red" }, to: { name: "Soon", color: "blue" } }), view),
    'renamed the label "Urgent" to "Soon" and changed its color from red to blue',
  );
  assert.equal(describeChange(entry("label_deleted", { name: "Urgent", color: "red", cards: 0 }), view), 'deleted the label "Urgent"');
  assert.equal(describeChange(entry("label_deleted", { name: "Urgent", color: "red", cards: 2 }), view), 'deleted the label "Urgent", which was on 2 cards');
});

test("a change of the people of the board names whoever the board still knows and says 'someone' for the rest", () => {
  const entry = (kind: string, data: Record<string, unknown>, user_id: string | null = "anna") => ({ kind, user_id, data });
  assert.equal(describeChange(entry("board_member_removed", { user_id: "bob", role: "editor" }), view), "removed Bob from the board");
  assert.equal(describeChange(entry("board_member_removed", { user_id: "gone", role: "editor" }), view), "removed someone from the board");
  assert.equal(describeChange(entry("board_member_removed", { user_id: "anna", role: "viewer", left: true }), view), "left the board");
  assert.equal(describeChange(entry("board_member_removed", { user_id: "bob", role: "editor", reason: "bot_retired" }, null), view), "Bob was removed from the board: the bot was deleted");
  assert.equal(describeChange(entry("board_member_role_changed", { user_id: "bob", from: "editor", to: "viewer" }), view), "changed the role of Bob from editor to viewer");
  assert.equal(describeChange(entry("board_team_added", { team_id: "t", role: "viewer" }), view), "added a team to the board as viewer");
  assert.equal(describeChange(entry("board_team_role_changed", { team_id: "t", from: "viewer", to: "editor" }), view), "changed the role of a team on the board from viewer to editor");
  assert.equal(describeChange(entry("board_team_removed", { team_id: "t", role: "editor" }), view), "removed a team from the board");
});
