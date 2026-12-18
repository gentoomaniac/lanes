// Run with `npm test`.
import assert from "node:assert/strict";
import { test } from "node:test";
import { checkExport } from "./personalExport.ts";

const file = (meta: object) => JSON.stringify({ format: "lanes-personal-export", version: 1, exported_at: "2026-12-18T10:00:00Z", comments: [], meta });

test("a complete export gives its date and the cut sections", () => {
  assert.deepEqual(checkExport(file({ complete: true, truncated: ["comments"] })), { truncated: ["comments"], date: "2026-12-18" });
  assert.deepEqual(checkExport(file({ complete: true })), { truncated: [], date: "2026-12-18" });
});

test("a file without meta.complete, cut text and other files are no export", () => {
  assert.equal(checkExport(file({ complete: false })), null);
  assert.equal(checkExport(file({})), null);
  const complete = file({ complete: true });
  assert.equal(checkExport(complete.slice(0, complete.length - 10)), null);
  assert.equal(checkExport('{"format":"other","meta":{"complete":true}}'), null);
  assert.equal(checkExport(""), null);
});
