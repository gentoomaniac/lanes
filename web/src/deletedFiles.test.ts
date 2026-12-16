// Run with `npm test`.
import assert from "node:assert/strict";
import { test } from "node:test";
import { deletedFileLabel, isStoredFilePath } from "./deletedFiles.ts";

test("a deleted image and a deleted file are told apart, with the name when there is one", () => {
  assert.equal(deletedFileLabel("image/png", "shot.png"), "Deleted image: shot.png");
  assert.equal(deletedFileLabel("application/pdf", "plan.pdf"), "Deleted file: plan.pdf");
  assert.equal(deletedFileLabel("image/png", ""), "Deleted image");
});

test("only the server's own file paths are looked up for a deleted file", () => {
  const id = "0b6f5d1e-3c1a-4b8e-9d7a-2f5e8c1a4b6d";
  assert.equal(isStoredFilePath(`/api/attachments/${id}`), true);
  assert.equal(isStoredFilePath(`/api/chat/files/${id}`), true);
  assert.equal(isStoredFilePath("/api/me"), false);
  assert.equal(isStoredFilePath(`/api/attachments/${id}/x`), false);
});
