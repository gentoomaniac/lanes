// Run with `npm test`.
import assert from "node:assert/strict";
import { test } from "node:test";
import { providerLogoutUrl } from "./providerLogout.ts";

test("the browser follows the address of the provider's sign-out page", () => {
  assert.equal(providerLogoutUrl({ end_session_url: "https://id.example.com/logout?client_id=lanes" }), "https://id.example.com/logout?client_id=lanes");
  assert.equal(providerLogoutUrl({ end_session_url: "http://id.lan/logout" }), "http://id.lan/logout");
});

test("no other answer sends the browser anywhere", () => {
  assert.equal(providerLogoutUrl(undefined), null);
  assert.equal(providerLogoutUrl({}), null);
  assert.equal(providerLogoutUrl({ end_session_url: "" }), null);
  assert.equal(providerLogoutUrl({ end_session_url: "javascript:alert(1)" }), null);
  assert.equal(providerLogoutUrl({ end_session_url: "//evil.example/" }), null);
  assert.equal(providerLogoutUrl({ end_session_url: "/login" }), null);
  assert.equal(providerLogoutUrl({ end_session_url: 7 }), null);
});
