import assert from "node:assert/strict";
import { test } from "node:test";
import { isSubmitShortcut, onSubmitShortcut } from "./submitShortcut.ts";

const key = (overrides: Partial<Parameters<typeof isSubmitShortcut>[0]>) => ({ key: "Enter", ctrlKey: false, metaKey: false, isComposing: false, keyCode: 13, ...overrides });

test("Ctrl+Enter and Cmd+Enter submit", () => {
  assert.equal(isSubmitShortcut(key({ ctrlKey: true })), true);
  assert.equal(isSubmitShortcut(key({ metaKey: true })), true);
});

test("plain Enter and other keys with Ctrl do not submit", () => {
  assert.equal(isSubmitShortcut(key({})), false);
  assert.equal(isSubmitShortcut(key({ key: "s", ctrlKey: true })), false);
});

test("Ctrl+Enter while an IME composes does not submit", () => {
  assert.equal(isSubmitShortcut(key({ ctrlKey: true, isComposing: true })), false);
  // Safari: the committing keydown comes after compositionend, with keyCode 229.
  assert.equal(isSubmitShortcut(key({ metaKey: true, keyCode: 229 })), false);
});

test("the handler prevents the line break only when it submits", () => {
  const calls: string[] = [];
  const handler = onSubmitShortcut(() => calls.push("submit"));
  handler({ nativeEvent: key({}), preventDefault: () => calls.push("prevent") });
  handler({ nativeEvent: key({ ctrlKey: true }), preventDefault: () => calls.push("prevent") });
  assert.deepEqual(calls, ["prevent", "submit"]);
});
