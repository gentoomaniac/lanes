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
  listeners = new Map<string, (message: { data: string }) => void>();
  addEventListener(name: string, listener: (message: { data: string }) => void) {
    this.listeners.set(name, listener);
  }
  /** The server sent a frame of this kind. */
  receive(name: string, data: unknown) {
    this.listeners.get(name)?.({ data: JSON.stringify(data) });
  }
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
const { followBoard, followChat, followOverview, RESYNC } = await import("./liveEvents.ts");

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

test("an overview alone opens the stream with its topic, gets its frames and a resync on every open, the first too", async () => {
  FakeEventSource.opened.length = 0;
  const events: unknown[] = [];
  const stop = followOverview("boards", (event) => events.push(event));
  await settle();
  assert.deepEqual(urls(), ["/api/me/events?overview=boards"]);

  latest().onopen?.();
  assert.deepEqual(events, [RESYNC]);
  latest().receive("overview", { topic: "boards" });
  assert.deepEqual(events, [RESYNC, { topic: "boards" }]);

  stop();
  await settle();
  assert.equal(latest().readyState, FakeEventSource.CLOSED, "nothing left to follow, no stream");
  assert.equal(urls().length, 1);
});

test("the overview stays in the URL while the board is refused, and a closed stream makes it resync", async () => {
  mock.timers.enable({ apis: ["setTimeout"] });
  FakeEventSource.opened.length = 0;
  const events: unknown[] = [];
  const stopOverview = followOverview("cards", (event) => events.push(event));
  const stopBoard = followBoard("b3", () => {}, () => {});
  await settle();
  assert.deepEqual(urls(), ["/api/me/events?board=b3&overview=cards"]);
  latest().onopen?.();
  events.length = 0;

  latest().refuse();
  await settle();
  assert.deepEqual(urls(), ["/api/me/events?board=b3&overview=cards", "/api/me/events?overview=cards"]);
  assert.deepEqual(events, [RESYNC]);

  stopBoard();
  await settle();
  stopOverview();
  await settle();
  mock.timers.reset();
});

test("a closed stream with only an overview is tried again", async () => {
  mock.timers.enable({ apis: ["setTimeout"] });
  FakeEventSource.opened.length = 0;
  const events: unknown[] = [];
  const stop = followOverview("boards", (event) => events.push(event));
  await settle();

  latest().refuse();
  assert.deepEqual(events, [RESYNC]);
  mock.timers.tick(2000);
  assert.equal(urls().length, 2);
  assert.equal(urls().at(-1), "/api/me/events?overview=boards");

  stop();
  await settle();
  mock.timers.reset();
});
