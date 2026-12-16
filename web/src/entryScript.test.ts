import assert from "node:assert/strict";
import { test } from "node:test";
import { entryScriptOf, withReloadAttempt } from "./entryScript.ts";

const appPage = '<head><meta name="lanes-app" content="1"><script src="/theme-paint.js"></script></head><script type="module" crossorigin src="/assets/index-Ab1.js"></script>';

test("the entry script of the app's page is found", () => {
  assert.equal(entryScriptOf(appPage), "/assets/index-Ab1.js");
});

test("a build is reloaded for once, however the servers alternate", () => {
  const afterA = withReloadAttempt([], "/assets/a.js");
  assert.deepEqual(afterA, ["/assets/a.js"]);
  const afterB = withReloadAttempt(afterA!, "/assets/b.js");
  assert.equal(withReloadAttempt(afterB!, "/assets/a.js"), null);
  assert.equal(withReloadAttempt(afterB!, "/assets/b.js"), null);
});

test("the remembered builds are bounded", () => {
  let attempted: string[] = [];
  for (let i = 0; i < 30; i++) attempted = withReloadAttempt(attempted, `/assets/${i}.js`)!;
  assert.equal(attempted.length, 20);
  assert.equal(attempted.at(-1), "/assets/29.js");
});

test("another page has none, however it looks", () => {
  assert.equal(entryScriptOf("<html><body>502 Bad Gateway</body></html>"), null);
  assert.equal(entryScriptOf('<script src="/assets/index-Ab1.js"></script>'), null);
});
