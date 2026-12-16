import assert from "node:assert/strict";
import { test } from "node:test";
import { activeTypers, clearTyper, isTypingAnnouncementDue, nextExpiryMs, pruneTypers, recordTyping, TYPING_EXPIRY_MS, TYPING_SEND_INTERVAL_MS, typingText } from "./typing.ts";

test("the text names one or two people and counts three or more as several", () => {
  assert.equal(typingText([]), "");
  assert.equal(typingText(["Ada"]), "Ada is typing…");
  assert.equal(typingText(["Ada", "Bob"]), "Ada and Bob are typing…");
  assert.equal(typingText(["Ada", "Bob", "Cy"]), "Several people are typing…");
});

test("a notice lasts until its expiry and a new event extends it", () => {
  const first = recordTyping({}, "ada", 1000);
  assert.deepEqual(activeTypers(first, 1000 + TYPING_EXPIRY_MS - 1), ["ada"]);
  assert.deepEqual(activeTypers(first, 1000 + TYPING_EXPIRY_MS), []);
  const renewed = recordTyping(first, "ada", 4000);
  assert.deepEqual(activeTypers(renewed, 1000 + TYPING_EXPIRY_MS), ["ada"]);
  assert.equal(nextExpiryMs(renewed), 4000 + TYPING_EXPIRY_MS);
});

test("people are listed in the order they started typing, expired ones left out", () => {
  let typers = recordTyping({}, "ada", 0);
  typers = recordTyping(typers, "bob", 5000);
  typers = recordTyping(typers, "ada", 5500);
  assert.deepEqual(activeTypers(typers, 5600), ["ada", "bob"]);
  assert.deepEqual(activeTypers(typers, 5000 + TYPING_EXPIRY_MS), ["ada"]);
});

test("pruning drops what ran out and keeps the rest", () => {
  const typers = recordTyping(recordTyping({}, "ada", 0), "bob", 4000);
  assert.deepEqual(pruneTypers(typers, TYPING_EXPIRY_MS), { bob: 4000 + TYPING_EXPIRY_MS });
});

test("a message clears its author and leaves the others", () => {
  const typers = recordTyping(recordTyping({}, "ada", 0), "bob", 0);
  assert.deepEqual(activeTypers(clearTyper(typers, "ada"), 1), ["bob"]);
  assert.equal(clearTyper(typers, "cy"), typers);
  assert.equal(nextExpiryMs(clearTyper(clearTyper(typers, "ada"), "bob")), null);
});

test("an announcement is due at once and then every interval", () => {
  assert.equal(isTypingAnnouncementDue(null, 0), true);
  assert.equal(isTypingAnnouncementDue(1000, 1000 + TYPING_SEND_INTERVAL_MS - 1), false);
  assert.equal(isTypingAnnouncementDue(1000, 1000 + TYPING_SEND_INTERVAL_MS), true);
});
