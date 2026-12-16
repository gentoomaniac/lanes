import assert from "node:assert/strict";
import { test } from "node:test";
import type { Attachment } from "../types.ts";
import { attachmentMarkdown, replacePlaceholder } from "./uploadMarkdown.ts";

const file = (filename: string, content_type: string): Attachment => ({
  id: "abc",
  card_id: "card",
  comment_id: null,
  filename,
  content_type,
  size_bytes: 1,
  uploaded_by: null,
  created_at: "2026-12-16T00:00:00Z",
  is_deleted: false,
});

test("an image is shown inline, any other file is a link", () => {
  assert.equal(attachmentMarkdown(file("shot.png", "image/png")), "![shot.png](/api/attachments/abc)");
  assert.equal(attachmentMarkdown(file("notes.txt", "text/plain")), "[notes.txt](/api/attachments/abc)");
});

test("brackets and backslashes in a name cannot end the link text", () => {
  assert.equal(attachmentMarkdown(file("a]b[c\\d.txt", "text/plain")), "[a\\]b\\[c\\\\d.txt](/api/attachments/abc)");
});

test("the replacement takes the placeholder's place and the caret follows the text", () => {
  const text = "before [P] after";
  assert.deepEqual(replacePlaceholder(text, "[P]", "[file](x)", 15), { text: "before [file](x) after", caret: 21 });
  assert.deepEqual(replacePlaceholder(text, "[P]", "[file](x)", 2), { text: "before [file](x) after", caret: 2 });
  assert.deepEqual(replacePlaceholder(text, "[P]", "[file](x)", 8), { text: "before [file](x) after", caret: 16 });
});

test("a dollar sign in the replacement is plain text", () => {
  assert.equal(replacePlaceholder("[P]", "[P]", "$&.txt", 0).text, "$&.txt");
});

test("a failed upload leaves no empty line", () => {
  assert.deepEqual(replacePlaceholder("one\n[P]\ntwo", "[P]", "", 11), { text: "one\ntwo", caret: 7 });
  assert.equal(replacePlaceholder("one\n[P]", "[P]", "", 7).text, "one");
  assert.equal(replacePlaceholder("[P]", "[P]", "", 0).text, "");
});

test("a placeholder the user deleted is not replaced", () => {
  assert.deepEqual(replacePlaceholder("typed over", "[P]", "[file](x)", 3), { text: "typed over", caret: 3 });
});
