// Run with `npm test`. Loads sw.template.js as the browser would run it, in a sandbox with the
// worker's globals replaced by recorders, and sends it the push events a push service would.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";
import vm from "node:vm";

const CHROME = "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/130.0 Safari/537.36";
const SAFARI = "Mozilla/5.0 (iPhone; CPU iPhone OS 17_5 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.5 Mobile/15E148 Safari/604.1";
const ORIGIN = "https://lanes.example.com";

interface FakeClient {
  url: string;
  visibilityState: "visible" | "hidden";
  focused: boolean;
  focus?: () => Promise<void>;
  postMessage?: (message: unknown) => void;
}

interface Options {
  userAgent?: string;
  userId?: string | null;
  windows?: FakeClient[];
  /** Answers of fetch, in order. */
  fetchAnswers?: { status: number; body?: unknown }[];
  /** Makes the worker wait for openWindows() before it looks at the windows. */
  holdWindows?: boolean;
}

/** What the worker made, as plain data: its objects come from another realm, which deepEqual tells apart. */
const plain = (value: unknown) => JSON.parse(JSON.stringify(value ?? null));

type Handler = (event: Record<string, unknown>) => void;

/** The worker with everything it touches recorded. */
function loadWorker({ userAgent = CHROME, userId = "u1", windows = [], fetchAnswers = [], holdWindows = false }: Options = {}) {
  const handlers: Record<string, Handler> = {};
  const record = { shown: [] as { title: string; options: Record<string, unknown>; close: () => void }[], closed: 0, unsubscribed: 0, badges: [] as number[], opened: [] as string[], fetches: [] as { url: string; init?: RequestInit }[] };
  const state = new Map<string, Response>([["/__state", Response.json({ userId, isSaving: false, isLoggingOut: false, operationId: 1 })]]);
  const cache = {
    match: async (key: string) => state.get(key)?.clone(),
    put: async (key: string, response: Response) => void state.set(key, response),
  };
  const navigator = { userAgent, setAppBadge: async (count: number) => void record.badges.push(count) };
  const self = {
    location: { origin: ORIGIN },
    navigator,
    addEventListener: (type: string, handler: Handler) => void (handlers[type] = handler),
    registration: {
      showNotification: async (title: string, options: Record<string, unknown>) => void record.shown.push({ title, options, close: () => void record.closed++ }),
      getNotifications: async () => record.shown,
      pushManager: { getSubscription: async () => ({ unsubscribe: async () => void record.unsubscribed++ }) },
    },
    clients: {
      matchAll: async () => (await gate, windows),
      openWindow: async (url: string) => void record.opened.push(url),
    },
  };
  const answers = [...fetchAnswers];
  let openGate: () => void = () => {};
  const gate = holdWindows ? new Promise<void>((resolve) => (openGate = resolve)) : Promise.resolve();
  const context = vm.createContext({
    self,
    navigator,
    caches: { open: async () => cache, keys: async () => [], delete: async () => true },
    fetch: async (url: string, init?: RequestInit) => {
      record.fetches.push({ url, init });
      const answer = answers.shift() ?? { status: 500 };
      return Response.json(answer.body ?? {}, { status: answer.status });
    },
    URL,
    Response,
    Headers,
    Request,
    AbortSignal,
    console,
    atob,
    btoa,
    Uint8Array,
  });
  const source = readFileSync(new URL("../sw.template.js", import.meta.url), "utf8").replace("__BUILD_VERSION__", "test").replace("__SHELL_FILES__", "[]");
  vm.runInContext(source, context);

  /** Sends the event and waits for what the worker made of it. */
  const dispatch = async (type: string, event: Record<string, unknown>) => {
    const pending: Promise<unknown>[] = [];
    handlers[type]?.({ ...event, waitUntil: (promise: Promise<unknown>) => pending.push(promise) });
    await Promise.all(pending);
  };
  const push = (payload: unknown) => dispatch("push", { data: { json: () => payload } });
  /** The page announces who is logged in. */
  const announce = (userId: string | null, operationId: number) => dispatch("message", { data: { type: "identity", userId, isSaving: false, operationId }, ports: [] });
  return { record, dispatch, push, announce, openWindows: () => openGate() };
}

const payload = (fields: Record<string, unknown> = {}) => ({
  v: 1,
  user_id: "u1",
  id: 4711,
  reason: "mention",
  only_hidden: false,
  unread: 3,
  title: "Anna",
  body: "mentioned you in a comment on LT-1 Plan (Work)",
  url: "/b/b1/c/c1",
  tag: "notification-4711",
  ...fields,
});

const visibleWindow: FakeClient = { url: `${ORIGIN}/b/b1`, visibilityState: "visible", focused: false };
const hiddenWindow: FakeClient = { url: `${ORIGIN}/b/b1`, visibilityState: "hidden", focused: false };

test("a push shows the notification of the desktop notifier, with the badge", async () => {
  const { record, push } = loadWorker();
  await push(payload());
  assert.deepEqual(plain(record.shown), [
    {
      title: "Anna",
      options: { body: "mentioned you in a comment on LT-1 Plan (Work)", tag: "notification-4711", icon: "/icon-192.png", badge: "/icon-192.png", data: { url: "/b/b1/c/c1", userId: "u1" } },
    },
  ]);
  assert.deepEqual(record.badges, [3]);
});

test("only-when-hidden shows nothing while a window is visible or has the focus", async () => {
  for (const window of [visibleWindow, { ...hiddenWindow, focused: true }]) {
    const { record, push } = loadWorker({ windows: [window] });
    await push(payload({ only_hidden: true }));
    assert.equal(record.shown.length, 0, JSON.stringify(window));
  }
});

test("only-when-hidden shows the notification when every window is hidden or there is none", async () => {
  for (const windows of [[], [hiddenWindow]]) {
    const { record, push } = loadWorker({ windows });
    await push(payload({ only_hidden: true }));
    assert.equal(record.shown.length, 1);
  }
});

test("without only-when-hidden a visible window does not matter", async () => {
  const { record, push } = loadWorker({ windows: [visibleWindow] });
  await push(payload({ only_hidden: false }));
  assert.equal(record.shown.length, 1);
});

test("on WebKit every push is shown, because a push that shows nothing costs the permission", async () => {
  const { record, push } = loadWorker({ userAgent: SAFARI, windows: [visibleWindow] });
  await push(payload({ only_hidden: true }));
  assert.equal(record.shown.length, 1);
});

test("a push for another account or without a login shows only the generic text and leaves push", async () => {
  for (const options of [{ userId: "somebody-else" }, { userId: null }]) {
    const { record, push } = loadWorker(options);
    await push(payload());
    assert.equal(record.unsubscribed, 1);
    assert.deepEqual(record.shown.map((shown) => [shown.title, shown.options.body]), [["Lanes", "You have a new notification"]]);
  }
});

test("a payload that cannot be read shows the generic notification", async () => {
  for (const unreadable of [null, "text", { v: 2 }]) {
    const { record, push } = loadWorker();
    await push(unreadable);
    assert.deepEqual(record.shown.map((shown) => shown.title), ["Lanes"]);
    assert.equal(record.unsubscribed, 0);
  }
  const { record, dispatch } = loadWorker();
  await dispatch("push", {
    data: {
      json: () => {
        throw new SyntaxError("not JSON");
      },
    },
  });
  assert.equal(record.shown.length, 1);
});

test("a click focuses the open window and tells it where to go", async () => {
  const posted: unknown[] = [];
  let isFocused = false;
  const app = { ...hiddenWindow, focus: async () => void (isFocused = true), postMessage: (message: unknown) => void posted.push(message) };
  const { record, dispatch } = loadWorker({ windows: [app] });
  let isClosed = false;
  await dispatch("notificationclick", { notification: { close: () => void (isClosed = true), data: { url: "/b/b1/c/c1", channelId: null } } });
  assert.deepEqual(plain({ isClosed, isFocused, posted, opened: record.opened }), { isClosed: true, isFocused: true, posted: [{ type: "open", url: "/b/b1/c/c1", channel_id: null }], opened: [] });
});

test("a click on a chat notification names the channel", async () => {
  const posted: unknown[] = [];
  const app = { ...hiddenWindow, focus: async () => {}, postMessage: (message: unknown) => void posted.push(message) };
  const { dispatch } = loadWorker({ windows: [app] });
  await dispatch("notificationclick", { notification: { close: () => {}, data: { url: "/", channelId: "ch1" } } });
  assert.deepEqual(plain(posted), [{ type: "open", url: "/", channel_id: "ch1" }]);
});

test("a click without an open window opens one at the path", async () => {
  const { record, dispatch } = loadWorker();
  await dispatch("notificationclick", { notification: { close: () => {}, data: { url: "/b/b1/c/c1?x=1#y" } } });
  assert.deepEqual(record.opened, ["/b/b1/c/c1?x=1#y"]);
});

test("a click never follows an address of another origin", async () => {
  for (const url of ["https://evil.example/phish", "//evil.example/phish", "javascript:alert(1)", undefined]) {
    const { record, dispatch } = loadWorker();
    await dispatch("notificationclick", { notification: { close: () => {}, data: { url } } });
    assert.deepEqual(record.opened, ["/"], String(url));
  }
});

test("a changed subscription is sent to the server with the endpoint it replaces", async () => {
  const newSubscription = { endpoint: "https://fcm.googleapis.com/new", getKey: () => new Uint8Array([1, 2, 3]).buffer, unsubscribe: async () => {} };
  const { record, dispatch } = loadWorker({ fetchAnswers: [{ status: 200, body: { enabled: true, vapid_public_key: "AQID" } }, { status: 200, body: { id: "s1" } }] });
  await dispatch("pushsubscriptionchange", { newSubscription, oldSubscription: { endpoint: "https://fcm.googleapis.com/old" } });
  assert.deepEqual(record.fetches.map((call) => call.url), ["/api/me/push/config", "/api/me/push-subscriptions"]);
  const put = record.fetches[1]?.init;
  assert.equal(put?.method, "PUT");
  assert.deepEqual(plain(put?.headers), { "Content-Type": "application/json", "X-Requested-With": "lanes" });
  assert.deepEqual(JSON.parse(String(put?.body)), { endpoint: "https://fcm.googleapis.com/new", keys: { p256dh: "AQID", auth: "AQID" }, old_endpoint: "https://fcm.googleapis.com/old" });
});

test("a changed subscription of a device removed from another device is dropped again", async () => {
  let unsubscribed = 0;
  const newSubscription = { endpoint: "https://fcm.googleapis.com/new", getKey: () => new Uint8Array([1]).buffer, unsubscribe: async () => void unsubscribed++ };
  const { dispatch } = loadWorker({ fetchAnswers: [{ status: 200, body: { enabled: true, vapid_public_key: "AQ" } }, { status: 410 }] });
  await dispatch("pushsubscriptionchange", { newSubscription, oldSubscription: { endpoint: "https://fcm.googleapis.com/old" } });
  assert.equal(unsubscribed, 1);
});

test("a changed subscription does nothing when nobody is logged in or push is off", async () => {
  const loggedOut = loadWorker({ userId: null });
  await loggedOut.dispatch("pushsubscriptionchange", { oldSubscription: { endpoint: "x" } });
  assert.equal(loggedOut.record.fetches.length, 0);

  const off = loadWorker({ fetchAnswers: [{ status: 200, body: { enabled: false } }] });
  await off.dispatch("pushsubscriptionchange", { oldSubscription: { endpoint: "x" } });
  assert.equal(off.record.fetches.length, 1);
});

test("a logout or a switch to another account closes what was shown", async () => {
  for (const next of [null, "somebody-else"]) {
    const { record, push, announce } = loadWorker();
    await push(payload());
    await announce(next, 2);
    assert.equal(record.closed, 1, String(next));
  }
  const { record, push, announce } = loadWorker();
  await push(payload());
  await announce("u1", 2); // the same account again changes nothing
  assert.equal(record.closed, 0);
});

test("a push that waits for the windows is shown before a logout closes things, never after", async () => {
  const { record, dispatch, announce, openWindows } = loadWorker({ windows: [hiddenWindow], holdWindows: true });
  const pushing = dispatch("push", { data: { json: () => payload({ only_hidden: true }) } });
  const loggingOut = announce(null, 2);
  openWindows();
  await Promise.all([pushing, loggingOut]);
  assert.deepEqual({ shown: record.shown.length, closed: record.closed }, { shown: 1, closed: 1 });
});

test("a click on a notification of another account is not followed", async () => {
  const { record, dispatch } = loadWorker({ userId: "u2" });
  await dispatch("notificationclick", { notification: { close: () => {}, data: { url: "/b/b1/c/c1", userId: "u1" } } });
  assert.deepEqual(record.opened, []);
});

test("a click on the generic notification opens the app", async () => {
  const { record, dispatch } = loadWorker();
  await dispatch("notificationclick", { notification: { close: () => {}, data: {} } });
  assert.deepEqual(record.opened, ["/"]);
});

test("a click that comes after a switch of account is not followed, and one that came before is", async () => {
  const posted: unknown[] = [];
  const app = { ...hiddenWindow, focus: async () => {}, postMessage: (message: unknown) => void posted.push(message) };
  const { record, dispatch, announce, openWindows } = loadWorker({ windows: [app], holdWindows: true });
  const before = dispatch("notificationclick", { notification: { close: () => {}, data: { url: "/b/b1", userId: "u1" } } });
  const switching = announce("u2", 2);
  const after = dispatch("notificationclick", { notification: { close: () => {}, data: { url: "/b/b2", userId: "u1" } } });
  openWindows();
  await Promise.all([before, switching, after]);
  assert.deepEqual(plain(posted), [{ type: "open", url: "/b/b1", channel_id: null }]);
  assert.deepEqual(record.opened, []);
});
