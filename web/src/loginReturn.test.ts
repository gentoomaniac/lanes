// Run with `npm test`.
import assert from "node:assert/strict";
import { test } from "node:test";
import { loginReturnPath } from "./loginReturn.ts";

test("the way back after a login keeps the query of the link", () => {
  assert.equal(loginReturnPath({ pathname: "/settings/preferences", search: "?confirm-mail=abc" }), "/settings/preferences?confirm-mail=abc");
  assert.equal(loginReturnPath({ pathname: "/cards", search: "" }), "/cards");
});
