// Run with `npm test`.
import assert from "node:assert/strict";
import { test } from "node:test";
import { extractLinkUrls, normalizeLinkUrl } from "./linkPreviewUrls.ts";

test("normalizeLinkUrl keeps http and https, drops the fragment and refuses the rest", () => {
  assert.equal(normalizeLinkUrl("https://Example.com/a#x"), "https://example.com/a");
  assert.equal(normalizeLinkUrl("http://example.com"), "http://example.com/");
  assert.equal(normalizeLinkUrl("ftp://example.com"), null);
  assert.equal(normalizeLinkUrl("https://user:pw@example.com/"), null);
  assert.equal(normalizeLinkUrl("not a link"), null);
});

test("extractLinkUrls takes a title that is one address, then the description", () => {
  assert.deepEqual(extractLinkUrls("https://a.example", "see [docs](https://b.example/docs). And https://c.example/x, then <https://d.example>", []), [
    "https://a.example/",
    "https://b.example/docs",
    "https://c.example/x",
  ]);
  assert.deepEqual(extractLinkUrls("Read this https://a.example", "", []), []);
  assert.deepEqual(extractLinkUrls("Title", "javascript:alert(1) file:///etc/passwd https://user:pw@example.com/", []), []);
});

test("dismissed addresses are skipped before the limit, so the next address takes the slot", () => {
  const description = "https://b.example https://c.example https://d.example https://e.example";
  assert.deepEqual(extractLinkUrls("https://a.example", description, ["https://b.example/", "https://d.example/"]), [
    "https://a.example/",
    "https://c.example/",
    "https://e.example/",
  ]);
});
