import assert from "node:assert/strict";
import { test } from "node:test";
import { placeBeside } from "./menuPosition.ts";

const viewport = { width: 1000, height: 800 };
const menu = { width: 200, height: 300 };
const click = (x: number, y: number) => ({ left: x, right: x, top: y });

test("a menu opens at the click when it fits", () => {
  assert.deepEqual(placeBeside(click(100, 100), menu, viewport), { left: 100, top: 100 });
});

test("a menu that does not fit on the right opens on the left of the click", () => {
  assert.deepEqual(placeBeside(click(900, 100), menu, viewport), { left: 700, top: 100 });
});

test("a menu that runs out at the bottom is shifted up", () => {
  assert.deepEqual(placeBeside(click(100, 700), menu, viewport), { left: 100, top: 492 });
});

test("a submenu opens next to the item that opened it, or on its left side", () => {
  const item = { left: 100, right: 300, top: 150 };
  assert.deepEqual(placeBeside(item, menu, viewport), { left: 300, top: 150 });
  const itemAtEdge = { left: 700, right: 900, top: 150 };
  assert.deepEqual(placeBeside(itemAtEdge, menu, viewport), { left: 500, top: 150 });
});

test("a menu larger than the viewport sticks to the margin", () => {
  assert.deepEqual(placeBeside(click(50, 50), { width: 1200, height: 900 }, viewport), { left: 8, top: 8 });
});
