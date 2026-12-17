// Run with `npm test`.
import assert from "node:assert/strict";
import { test } from "node:test";
import { isWorkerNotifying, repairSubscription, turnOnPush, type BrowserSubscription, type PushConfig, type PushDeps, type SubscriptionBody } from "./pushLogic.ts";

const KEY = "current-key";
const config: PushConfig = { enabled: true, vapid_public_key: KEY, key_id: "abcd1234" };

class HttpError extends Error {
  status: number;
  code?: string;
  constructor(status: number, code?: string) {
    super(`status ${status}`);
    this.status = status;
    this.code = code;
  }
}

/** A browser and server that record what happens. */
function fakes(overrides: Partial<PushDeps> = {}, stored: { endpoint: string; serverKey: string } | null = { endpoint: "old-endpoint", serverKey: KEY }) {
  const log = { unsubscribed: [] as string[], subscribedWith: [] as string[], put: [] as SubscriptionBody[], requestedPermission: 0 };
  const subscription = (endpoint: string, serverKey: string): BrowserSubscription => ({
    endpoint,
    serverKey,
    keys: { p256dh: `p256dh-of-${endpoint}`, auth: `auth-of-${endpoint}` },
    unsubscribe: async () => void log.unsubscribed.push(endpoint),
  });
  const existing = stored && subscription(stored.endpoint, stored.serverKey);
  let made = 0;
  const deps: PushDeps = {
    permission: () => "granted",
    requestPermission: async () => (log.requestedPermission++, "granted" as NotificationPermission),
    loadConfig: async () => config,
    getSubscription: async () => existing,
    subscribe: async (serverKey) => (log.subscribedWith.push(serverKey), subscription(`new-endpoint-${++made}`, serverKey)),
    putSubscription: async (body) => (log.put.push(body), { id: "sub-1" }),
    ...overrides,
  };
  return { deps, log };
}

test("a subscription the server confirmed for the current key makes the worker the notifier", async () => {
  const { deps, log } = fakes();
  const state = await repairSubscription(deps);
  assert.deepEqual(state, { kind: "on", id: "sub-1" });
  assert.equal(isWorkerNotifying(state), true);
  assert.deepEqual(log.put, [{ endpoint: "old-endpoint", keys: { p256dh: "p256dh-of-old-endpoint", auth: "auth-of-old-endpoint" } }]);
  assert.equal(log.put[0]?.move, undefined, "the repair on load never takes an endpoint from another account");
});

test("every other state leaves the desktop notifications to the tab", async () => {
  const reject = (status: number, code?: string) => async () => Promise.reject(new HttpError(status, code));
  const cases: { name: string; overrides?: Partial<PushDeps>; hasSubscription?: boolean }[] = [
    { name: "push off on the server", overrides: { loadConfig: async () => ({ ...config, enabled: false }) } },
    { name: "no subscription in this browser", hasSubscription: false },
    { name: "the config cannot be loaded", overrides: { loadConfig: reject(500) } },
    { name: "the subscription cannot be read", overrides: { getSubscription: async () => Promise.reject(new Error("no worker")) } },
    { name: "the server answers 500", overrides: { putSubscription: reject(500) } },
    { name: "there is no connection", overrides: { putSubscription: async () => Promise.reject(new Error("offline")) } },
    { name: "the device was removed from another device", overrides: { putSubscription: reject(410, "push_device_removed") } },
    { name: "the endpoint belongs to another account", overrides: { putSubscription: reject(409, "push_endpoint_taken") } },
  ];
  for (const { name, overrides, hasSubscription = true } of cases) {
    const { deps } = fakes(overrides, hasSubscription ? undefined : null);
    assert.equal(isWorkerNotifying(await repairSubscription(deps)), false, name);
  }
});

test("a device removed from another device unsubscribes itself", async () => {
  const { deps, log } = fakes({ putSubscription: async () => Promise.reject(new HttpError(410, "push_device_removed")) });
  assert.deepEqual(await repairSubscription(deps), { kind: "removed" });
  assert.deepEqual(log.unsubscribed, ["old-endpoint"]);
});

test("the endpoint of another account is reported, not taken", async () => {
  const { deps } = fakes({ putSubscription: async () => Promise.reject(new HttpError(409, "push_endpoint_taken")) });
  assert.deepEqual(await repairSubscription(deps), { kind: "taken" });
});

test("a reset of the keys subscribes again with the new key when the permission is there", async () => {
  const { deps, log } = fakes({}, { endpoint: "stale-endpoint", serverKey: "previous-key" });
  const state = await repairSubscription(deps);
  assert.deepEqual(state, { kind: "on", id: "sub-1" });
  assert.deepEqual(log.unsubscribed, ["stale-endpoint"]);
  assert.deepEqual(log.subscribedWith, [KEY]);
  assert.equal(log.put[0]?.endpoint, "new-endpoint-1");
});

test("a reset of the keys without the permission leaves the user to turn push on again", async () => {
  const { deps, log } = fakes({ permission: () => "default" }, { endpoint: "stale-endpoint", serverKey: "previous-key" });
  assert.deepEqual(await repairSubscription(deps), { kind: "off" });
  assert.deepEqual(log.unsubscribed, ["stale-endpoint"]);
  assert.deepEqual(log.put, []);
});

test("turning push on asks for the permission first and takes the endpoint over", async () => {
  const { deps, log } = fakes({}, null);
  assert.deepEqual(await turnOnPush(deps), { kind: "on", id: "sub-1" });
  assert.equal(log.requestedPermission, 1);
  assert.equal(log.put[0]?.move, true);
  assert.deepEqual(log.subscribedWith, [KEY]);
});

test("turning push on reuses the subscription of the browser", async () => {
  const { deps, log } = fakes();
  assert.deepEqual(await turnOnPush(deps), { kind: "on", id: "sub-1" });
  assert.deepEqual(log.subscribedWith, []);
  assert.equal(log.put[0]?.endpoint, "old-endpoint");
});

test("turning push on without the permission subscribes to nothing", async () => {
  const { deps, log } = fakes({ requestPermission: async () => "denied" });
  assert.deepEqual(await turnOnPush(deps), { kind: "denied" });
  assert.deepEqual(log.put, []);
  assert.deepEqual(log.subscribedWith, []);
});

test("turning push on after a removal from another device subscribes with a new endpoint", async () => {
  const seen: SubscriptionBody[] = [];
  const { deps, log } = fakes({
    putSubscription: async (body) => {
      seen.push(body);
      if (seen.length === 1) throw new HttpError(410, "push_device_removed");
      return { id: "sub-2" };
    },
  });
  assert.deepEqual(await turnOnPush(deps), { kind: "on", id: "sub-2" });
  assert.deepEqual(
    seen.map((body) => body.endpoint),
    ["old-endpoint", "new-endpoint-1"],
  );
  assert.deepEqual(log.unsubscribed, ["old-endpoint"]);
});

test("turning push on at the limit of devices says so", async () => {
  const { deps } = fakes({ putSubscription: async () => Promise.reject(new HttpError(409, "push_device_limit")) });
  assert.deepEqual(await turnOnPush(deps), { kind: "limit" });
});

test("a subscription whose key the browser does not tell is kept and confirmed, not renewed on every load", async () => {
  const { deps, log } = fakes({}, { endpoint: "old-endpoint", serverKey: "" });
  assert.deepEqual(await repairSubscription(deps), { kind: "on", id: "sub-1" });
  assert.deepEqual(log.unsubscribed, []);
  assert.deepEqual(log.subscribedWith, []);
  const failing = fakes({ putSubscription: async () => Promise.reject(new HttpError(500)) }, { endpoint: "old-endpoint", serverKey: "" });
  assert.equal(isWorkerNotifying(await repairSubscription(failing.deps)), false);
});
