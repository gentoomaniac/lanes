// Run with `npm test`.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";
import type { NotificationEntry, NotificationSettings } from "../notifications/types.ts";
import { isWanted, kindOfEntry, textOfEntry } from "./policy.ts";

const allOn: NotificationSettings = {
  watch_created_boards: true,
  watch_created_cards: true,
  watch_cards_added_to: true,
  browser_notifications: true,
  browser_chat_messages: true,
  browser_mentions: true,
  browser_card_updates: true,
  browser_added: true,
  browser_due_soon: true,
  browser_only_hidden: false,
  push_show_text: true,
  mail_notifications: false,
  mail_mentions: true,
  mail_added: true,
  mail_due_soon: true,
  mail_card_updates: true,
  mail_digest_minutes: 10,
  mail_confirmed: false,
  mail_refused: false,
  mail_available: false,
  daily_summary: false,
  daily_summary_hour: 7,
  daily_summary_frequency: "daily",
  daily_summary_weekday: 7,
  daily_summary_time_zone: null,
  daily_summary_boards: [],
  daily_summary_all_boards: true,
  daily_summary_assigned_only: true,
  daily_summary_overdue: true,
  daily_summary_due: true,
  daily_summary_soon: true,
  daily_summary_soon_days: 7,
  daily_summary_changed: true,
  daily_summary_notifications: true,
  daily_summary_available: false,
  daily_summary_zone_valid: true,
};

const entry = (fields: Partial<NotificationEntry>) =>
  ({
    id: 1,
    kind: "comment_added",
    reason: "watching",
    is_read: false,
    created_at: "",
    actor: { name: "Ada" },
    card: { id: "c1", title: "Fix it" },
    board: { id: "b1", title: "Work" },
    team: null,
    to_list: null,
    channel_id: null,
    data: {},
    ...fields,
  }) as NotificationEntry;

test("classifies entries by why the user got them", () => {
  assert.equal(kindOfEntry(entry({ reason: "mention" })), "mention");
  assert.equal(kindOfEntry(entry({ reason: "added", kind: "card_member_added" })), "added");
  assert.equal(kindOfEntry(entry({ reason: "due", kind: "card_due_soon", actor: null })), "due_soon");
  assert.equal(kindOfEntry(entry({ reason: "chat", kind: "chat_message" })), "chat_message");
  assert.equal(kindOfEntry(entry({ reason: "watching" })), "card_update");
});

test("shows nothing while the master switch is off", () => {
  assert.equal(isWanted({ ...allOn, browser_notifications: false }, "mention", true), false);
});

test("each kind follows its own switch", () => {
  assert.equal(isWanted({ ...allOn, browser_due_soon: false }, "due_soon", true), false);
  assert.equal(isWanted({ ...allOn, browser_due_soon: false }, "added", true), true);
  assert.equal(isWanted({ ...allOn, browser_chat_messages: false }, "chat_message", true), false);
});

test("only-when-hidden waits for a hidden tab", () => {
  const onlyHidden = { ...allOn, browser_only_hidden: true };
  assert.equal(isWanted(onlyHidden, "mention", false), false);
  assert.equal(isWanted(onlyHidden, "mention", true), true);
  assert.equal(isWanted(allOn, "mention", false), true);
});

test("a chat mention also counts for someone who wants all chat messages", () => {
  const chatOnly = { ...allOn, browser_mentions: false };
  assert.equal(isWanted(chatOnly, "mention", true), false);
  assert.equal(isWanted(chatOnly, "mention", true, true), true);
  assert.equal(isWanted({ ...chatOnly, browser_chat_messages: false }, "mention", true, true), false);
});

test("words an entry and says where it leads", () => {
  const text = textOfEntry(entry({ kind: "card_moved", to_list: { id: "l", title: "Done" } }));
  assert.deepEqual(text, { title: "Ada", body: "moved Fix it to Done (Work)", path: "/b/b1/c/c1", channelId: null });
  const chat = textOfEntry(entry({ kind: "chat_mentioned", reason: "mention", card: null, channel_id: "ch1" }));
  assert.equal(chat.path, null);
  assert.equal(chat.channelId, "ch1");
  const message = textOfEntry(entry({ kind: "chat_message", reason: "chat", card: null, board: { id: "b1", title: "Work" }, channel_id: "ch1", data: { excerpt: "see you" } }));
  assert.deepEqual(message, { title: "Ada", body: "wrote in the chat of Work “see you”", path: null, channelId: "ch1" });
  assert.equal(textOfEntry(entry({ kind: "card_due_soon", actor: null })).title, "Lanes");
});

// The server mirrors kindOfEntry, isWanted and textOfEntry for push notifications
// (pkg/api/notification_text.go) and checks the same examples; the file was made from this code.
const examples = JSON.parse(readFileSync(new URL("../../../pkg/api/testdata/notification_wording.json", import.meta.url), "utf8"));

test("the wording examples shared with the server are what this code says", () => {
  for (const example of examples.entries) {
    const text = textOfEntry(example.entry);
    assert.equal(kindOfEntry(example.entry), example.kind, example.name);
    assert.deepEqual({ title: text.title, body: text.body, path: text.path, channel_id: text.channelId }, example.text, example.name);
  }
});

test("the switch examples shared with the server are what this code says (for a hidden tab)", () => {
  const kindSwitches = ["browser_chat_messages", "browser_mentions", "browser_card_updates", "browser_added", "browser_due_soon"];
  for (const example of examples.wanted) {
    const settings = {
      ...allOn,
      browser_notifications: example.master,
      ...Object.fromEntries(kindSwitches.map((name) => [name, example.on.includes(name)])),
    };
    assert.equal(isWanted(settings, example.kind, true, example.is_chat_mention), example.wanted, JSON.stringify(example));
  }
});
