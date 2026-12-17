import assert from "node:assert/strict";
import { mock, test } from "node:test";
import { throttleReload } from "./throttledReload.ts";

function setup(isHidden = () => false) {
  mock.timers.enable({ apis: ["setTimeout", "setInterval", "Date"], now: 1_000_000 });
  let reloads = 0;
  const throttled = throttleReload(() => reloads++, isHidden);
  return { throttled, reloads: () => reloads };
}

test("the first request reloads at once, the ones within two seconds merge into one later reload", () => {
  const { throttled, reloads } = setup();
  throttled.request();
  assert.equal(reloads(), 1);

  mock.timers.tick(500);
  throttled.request();
  throttled.request();
  mock.timers.tick(1000);
  assert.equal(reloads(), 1);
  mock.timers.tick(500);
  assert.equal(reloads(), 2, "one trailing reload for both requests");

  mock.timers.tick(10_000);
  assert.equal(reloads(), 2, "nothing more without a request");
  throttled.request();
  assert.equal(reloads(), 3, "a request after the pause is a leading edge again");
  throttled.stop();
  mock.timers.reset();
});

test("a hidden page reloads once when it is shown, and not before", () => {
  let isHidden = true;
  const { throttled, reloads } = setup(() => isHidden);
  throttled.request();
  throttled.request();
  mock.timers.tick(10_000);
  assert.equal(reloads(), 0);

  throttled.pageShown();
  isHidden = false;
  throttled.pageShown();
  assert.equal(reloads(), 1);
  throttled.pageShown();
  assert.equal(reloads(), 1, "nothing stale, nothing to reload");
  throttled.stop();
  mock.timers.reset();
});

test("a suspended stream makes the page reload every minute, and stopping ends it", () => {
  const { throttled, reloads } = setup();
  throttled.pollInstead();
  mock.timers.tick(59_999);
  assert.equal(reloads(), 0);
  mock.timers.tick(1);
  assert.equal(reloads(), 1);
  mock.timers.tick(60_000);
  assert.equal(reloads(), 2);

  throttled.stop();
  mock.timers.tick(120_000);
  assert.equal(reloads(), 2);
  mock.timers.reset();
});

test("the fallback ends when the stream follows the boards again", () => {
  const { throttled, reloads } = setup();
  throttled.pollInstead();
  throttled.stopPolling();
  mock.timers.tick(180_000);
  assert.equal(reloads(), 0);
  throttled.stop();
  mock.timers.reset();
});

test("a page that is shown with nothing stale does not reload", () => {
  const { throttled, reloads } = setup();
  throttled.pageShown();
  assert.equal(reloads(), 0);
  throttled.stop();
  mock.timers.reset();
});

test("a page hidden while a reload waits does not reload until it is shown", () => {
  let isHidden = false;
  const { throttled, reloads } = setup(() => isHidden);
  throttled.request();
  mock.timers.tick(100);
  throttled.request();
  isHidden = true;
  mock.timers.tick(5000);
  assert.equal(reloads(), 1);

  isHidden = false;
  throttled.pageShown();
  assert.equal(reloads(), 2);
  throttled.stop();
  mock.timers.reset();
});
