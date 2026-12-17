// What a browser's push subscription is to the server, decided apart from the browser and the
// network so that it can be tested with fakes; see "Web Push and mail copies" in docs/design.md.

/** GET /api/me/push/config. */
export interface PushConfig {
  enabled: boolean;
  /** The key to subscribe with, base64url. */
  vapid_public_key: string;
  key_id: string;
}

/** A subscription of this browser as the code here needs it, whatever the PushSubscription says. */
export interface BrowserSubscription {
  endpoint: string;
  /** The application server key it was made with, base64url; empty when the browser does not tell. */
  serverKey: string;
  keys: { p256dh: string; auth: string };
  unsubscribe(): Promise<unknown>;
}

/** The body of PUT /api/me/push-subscriptions. */
export interface SubscriptionBody {
  endpoint: string;
  keys: { p256dh: string; auth: string };
  /** Only the button that turns push on may take a subscription over from another account. */
  move?: boolean;
}

/** What the page can do; the browser's and the server's side of it. */
export interface PushDeps {
  permission(): NotificationPermission;
  /** Asks for the permission; it must run from the click that turns push on. */
  requestPermission(): Promise<NotificationPermission>;
  loadConfig(): Promise<PushConfig>;
  getSubscription(): Promise<BrowserSubscription | null>;
  subscribe(serverKey: string): Promise<BrowserSubscription>;
  /** Rejects with an error that has the HTTP status and the server's code (ApiError). */
  putSubscription(body: SubscriptionBody): Promise<{ id: string }>;
}

export type PushState =
  | { kind: "checking" }
  /** This browser or page cannot get push; `why` says what is missing. */
  | { kind: "unsupported"; why: "insecure" | "browser" | "ios-home-screen" }
  /** The admin turned push off (or the page is not served over https): nothing shows. */
  | { kind: "disabled" }
  /** No subscription in this browser. */
  | { kind: "off" }
  /** The server has this browser's subscription: the worker shows its notifications. */
  | { kind: "on"; id: string }
  /** The device was removed from another device. */
  | { kind: "removed" }
  /** This browser's subscription belongs to another account on this computer. */
  | { kind: "taken" }
  /** The browser blocks notifications from this site. */
  | { kind: "denied" }
  | { kind: "limit" }
  | { kind: "error"; message: string };

interface FailedRequest {
  status?: number;
  code?: string;
  message?: string;
}

const failure = (error: unknown): FailedRequest => (typeof error === "object" && error !== null ? error : {});

/** A browser that does not tell the key of a subscription is taken to have the current one: the server confirms it. */
function hasOtherKey(subscription: BrowserSubscription, config: PushConfig): boolean {
  return subscription.serverKey !== "" && subscription.serverKey !== config.vapid_public_key;
}

/** The only state in which a tab leaves the desktop notifications to the service worker. */
export function isWorkerNotifying(state: PushState): boolean {
  return state.kind === "on";
}

/**
 * Runs once per page load and again when the settings open: confirms this browser's subscription
 * to the server (the PUT is idempotent, and brings back what the server lost when access ended or a
 * change of subscription failed) and says whether the worker now shows the notifications. A tab
 * stays the notifier unless the server surely has the subscription, for the current key, and
 * push is on; whatever fails leaves the desktop notifications as they are.
 */
export async function repairSubscription(deps: PushDeps): Promise<PushState> {
  let config: PushConfig;
  let subscription: BrowserSubscription | null;
  try {
    config = await deps.loadConfig();
    if (!config.enabled) return { kind: "disabled" };
    subscription = await deps.getSubscription();
  } catch (error) {
    return { kind: "error", message: failure(error).message ?? "Push notifications could not be checked." };
  }
  if (!subscription) return { kind: "off" };

  try {
    if (hasOtherKey(subscription, config)) {
      // The admin reset the keys: the subscription is useless. Without the permission already
      // given this cannot be silent, so the user turns push on again.
      await subscription.unsubscribe();
      if (deps.permission() !== "granted") return { kind: "off" };
      subscription = await deps.subscribe(config.vapid_public_key);
    }
    const { id } = await deps.putSubscription({ endpoint: subscription.endpoint, keys: subscription.keys });
    return { kind: "on", id };
  } catch (error) {
    const { status, code } = failure(error);
    if (status === 410) {
      await subscription.unsubscribe();
      return { kind: "removed" };
    }
    if (status === 409 && code === "push_endpoint_taken") return { kind: "taken" };
    if (status === 409 && code === "push_device_limit") return { kind: "limit" };
    return { kind: "error", message: failure(error).message ?? "This browser's subscription could not be saved." };
  }
}

/**
 * The button "Turn on push notifications in this browser": asks for the permission, subscribes (or
 * takes the subscription this browser has) and tells the server, which may move it from another
 * account that used this browser.
 */
export async function turnOnPush(deps: PushDeps): Promise<PushState> {
  if ((await deps.requestPermission()) !== "granted") return { kind: "denied" };
  try {
    const config = await deps.loadConfig();
    if (!config.enabled) return { kind: "disabled" };
    let subscription = await deps.getSubscription();
    if (subscription && hasOtherKey(subscription, config)) {
      await subscription.unsubscribe();
      subscription = null;
    }
    subscription ??= await deps.subscribe(config.vapid_public_key);
    try {
      const { id } = await deps.putSubscription({ endpoint: subscription.endpoint, keys: subscription.keys, move: true });
      return { kind: "on", id };
    } catch (error) {
      if (failure(error).status !== 410) throw error;
      // The device was removed from another one; a new subscription has a new endpoint.
      await subscription.unsubscribe();
      subscription = await deps.subscribe(config.vapid_public_key);
      const { id } = await deps.putSubscription({ endpoint: subscription.endpoint, keys: subscription.keys, move: true });
      return { kind: "on", id };
    }
  } catch (error) {
    if (failure(error).code === "push_device_limit") return { kind: "limit" };
    return { kind: "error", message: failure(error).message ?? "Push notifications could not be turned on." };
  }
}
