import assert from "node:assert/strict";
import { test } from "node:test";
import { firstLine, inboxCardText } from "./inboxCard.ts";

test("a short text is the title as it was typed, an address included", () => {
  assert.deepEqual(inboxCardText("  buy milk "), { title: "buy milk" });
  const address = "https://example.com/article?utm=1";
  assert.deepEqual(inboxCardText(address), { title: address });
});

test("an address that is too long for a title keeps its host as the title and goes whole into the description", () => {
  const address = `https://example.com/${"a".repeat(600)}`;
  assert.deepEqual(inboxCardText(address), { title: "example.com", description: address });
});

test("a long text that is no address keeps its beginning as the title", () => {
  const text = `${"word ".repeat(200)}end`;
  const card = inboxCardText(text);
  assert.equal(card.description, text.trim());
  assert.ok(card.title.endsWith("…") && card.title.length <= 81, card.title);
});

test("the title limit counts characters, as the server does", () => {
  assert.deepEqual(inboxCardText("😀".repeat(512)), { title: "😀".repeat(512) });
  assert.equal(inboxCardText("😀".repeat(513)).description, "😀".repeat(513));
});

test("the list shows the first line that has text", () => {
  assert.equal(firstLine("\n\n  # Heading\nmore"), "# Heading");
  assert.equal(firstLine(""), "");
});
