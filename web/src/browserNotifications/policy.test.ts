// Run with `npm test`.
import assert from "node:assert/strict";
import { test } from "node:test";
import type { NotificationEntry, NotificationSettings } from "../notifications/types.ts";
import { isMentioned, isWanted, kindOfEntry, plainChatBody, textOfEntry } from "./policy.ts";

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

test("finds a mention of the user in a chat body", () => {
  const me = "11111111-1111-1111-1111-111111111111";
  assert.equal(isMentioned(`hi @user:${me}!`, me), true);
  assert.equal(isMentioned("hi @user:22222222-2222-2222-2222-222222222222", me), false);
});

test("turns references of a chat body into text", () => {
  const user = "11111111-1111-1111-1111-111111111111";
  const card = "33333333-3333-3333-3333-333333333333";
  const hidden = "44444444-4444-4444-4444-444444444444";
  const text = plainChatBody(`@user:${user} see #card:${card} and #card:${hidden}`, { [user]: { name: "Bob" } }, { [card]: { title: "Fix it" }, [hidden]: null });
  assert.equal(text, "@Bob see #Fix it and #hidden card");
});

test("words an entry and says where it leads", () => {
  const text = textOfEntry(entry({ kind: "card_moved", to_list: { id: "l", title: "Done" } }));
  assert.deepEqual(text, { title: "Ada", body: "moved Fix it to Done (Work)", path: "/b/b1/c/c1", channelId: null });
  const chat = textOfEntry(entry({ kind: "chat_mentioned", reason: "mention", card: null, channel_id: "ch1" }));
  assert.equal(chat.path, null);
  assert.equal(chat.channelId, "ch1");
  assert.equal(textOfEntry(entry({ kind: "card_due_soon", actor: null })).title, "Lanes");
});
