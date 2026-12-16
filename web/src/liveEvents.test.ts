import assert from "node:assert/strict";
import { mock, test } from "node:test";

// liveEvents.ts talks to the browser's EventSource and window as soon as it is imported.
class FakeEventSource {
  static readonly CLOSED = 2;
  static opened: FakeEventSource[] = [];
  readyState = 0;
  onopen: (() => void) | null = null;
  onerror: (() => void) | null = null;
  url: string;
  constructor(url: string) {
    this.url = url;
    FakeEventSource.opened.push(this);
  }
  addEventListener() {}
  close() {
    this.readyState = FakeEventSource.CLOSED;
  }
  /** The server answered with an error status: the browser does not retry by itself. */
  refuse() {
    this.readyState = FakeEventSource.CLOSED;
    this.onerror?.();
  }
}
Object.assign(globalThis, {
  EventSource: FakeEventSource,
  window: { addEventListener() {} },
  document: { addEventListener() {}, visibilityState: "visible" },
});
// The two modules below reach into the service worker and React, which this test does not need.
mock.module("./offlineSaving.ts", { exports: { forgetSavedBoards: async () => {} } });
mock.module("./online.ts", { exports: { reportNetworkFailure() {} } });
const { followBoard, followChat, RESYNC } = await import("./liveEvents.ts");

const urls = () => FakeEventSource.opened.map((source) => source.url);
const latest = () => FakeEventSource.opened[FakeEventSource.opened.length - 1];
const settle = () => new Promise<void>((resolve) => queueMicrotask(resolve));

test("a refused board is tried again with a growing pause, and the page shows it is not live", async () => {
  mock.timers.enable({ apis: ["setTimeout"] });
  const events: unknown[] = [];
  const liveChanges: boolean[] = [];
  const stopChat = followChat(() => {});
  const stop = followBoard("b1", (event) => events.push(event), (isLive) => liveChanges.push(isLive));
  await settle();
  latest().onopen?.();
  assert.deepEqual(liveChanges, [true]);

  latest().refuse();
  await settle();
  // The stream goes on without the board at once, and the page refetches.
  assert.deepEqual(urls(), ["/api/me/events?board=b1", "/api/me/events"]);
  assert.deepEqual(events, [RESYNC]);
  latest().onopen?.();
  assert.equal(liveChanges.at(-1), false);

  mock.timers.tick(1999);
  assert.equal(urls().length, 2);
  mock.timers.tick(1);
  assert.equal(urls().at(-1), "/api/me/events?board=b1");

  // The server is still down: the next pause is longer.
  latest().refuse();
  assert.equal(urls().at(-1), "/api/me/events");
  mock.timers.tick(3999);
  assert.equal(urls().length, 4);
  mock.timers.tick(1);
  assert.equal(urls().at(-1), "/api/me/events?board=b1");

  latest().onopen?.();
  assert.equal(liveChanges.at(-1), true);
  stop();
  stopChat();
  mock.timers.reset();
});

test("a closed stream without a board is tried again too, and leaving the board stops the retries", async () => {
  mock.timers.enable({ apis: ["setTimeout"] });
  FakeEventSource.opened.length = 0;
  const stopChat = followChat(() => {});
  await settle();
  latest().refuse();
  mock.timers.tick(2000);
  assert.equal(urls().length, 2);

  const stopBoard = followBoard("b2", () => {}, () => {});
  await settle();
  latest().refuse();
  await settle();
  const opened = urls().length;
  stopBoard();
  await settle();
  mock.timers.tick(60_000);
  assert.equal(urls().length, opened + 1, "only the reopen of the stop, no retry");
  stopChat();
  mock.timers.reset();
});
