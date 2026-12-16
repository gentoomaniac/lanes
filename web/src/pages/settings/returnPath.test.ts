import assert from "node:assert/strict";
import { test } from "node:test";
import { rememberSettingsReturn, settingsReturnPath } from "./returnPath.ts";

test("the close button leads back to the last returnable page", () => {
  assert.equal(settingsReturnPath(), "/");
  rememberSettingsReturn("/b/board-1");
  assert.equal(settingsReturnPath(), "/b/board-1");
  rememberSettingsReturn("/b/board-1/c/card-2");
  assert.equal(settingsReturnPath(), "/b/board-1/c/card-2");
  // Settings pages, redirects and the Trello connect page are never a place to return to.
  for (const path of ["/settings/profile", "/t/team-1", "/import/trello/connect", "/login", "/b/x/c/y/z"]) {
    rememberSettingsReturn(path);
    assert.equal(settingsReturnPath(), "/b/board-1/c/card-2", path);
  }
  rememberSettingsReturn("/admin");
  assert.equal(settingsReturnPath(), "/admin");
});
