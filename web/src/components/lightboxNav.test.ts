// Run with `npm test`.
import assert from "node:assert/strict";
import { test } from "node:test";
import { adjacentImage, isPlainClick, swipeDirection } from "./lightboxNav.ts";

test("the arrows wrap around the images", () => {
  assert.equal(adjacentImage(0, -1, 3), 2);
  assert.equal(adjacentImage(2, 1, 3), 0);
  assert.equal(adjacentImage(1, 1, 3), 2);
});

test("a swipe left shows the next image, right the previous one, a small move none", () => {
  assert.equal(swipeDirection(-80), 1);
  assert.equal(swipeDirection(80), -1);
  assert.equal(swipeDirection(-20), null);
});

test("only a plain click opens the overlay, one that asks for a new tab or a download does not", () => {
  const click = { button: 0, ctrlKey: false, metaKey: false, shiftKey: false, altKey: false };
  assert.equal(isPlainClick(click), true);
  assert.equal(isPlainClick({ ...click, ctrlKey: true }), false);
  assert.equal(isPlainClick({ ...click, button: 1 }), false);
});
