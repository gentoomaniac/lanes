import { useSyncExternalStore } from "react";
import { api } from "../api";
import { repairSubscription, turnOnPush, type BrowserSubscription, type PushConfig, type PushDeps, type PushState } from "./pushLogic";

// This browser's push subscription as the page knows it, shared by the settings and the notifier
// (which leaves the desktop notifications to the service worker once the server has the
// subscription). The decisions are in pushLogic.ts.

const WORKER_READY_TIMEOUT_MS = 5000;
const LOGOUT_TIMEOUT_MS = 3000;

function toBase64Url(buffer: ArrayBuffer | null): string {
  if (!buffer) return "";
  return btoa(String.fromCharCode(...new Uint8Array(buffer)))
    .replaceAll("+", "-")
    .replaceAll("/", "_")
    .replace(/=+$/, "");
}

function fromBase64Url(text: string): Uint8Array<ArrayBuffer> {
  const padded = text.replaceAll("-", "+").replaceAll("_", "/").padEnd(Math.ceil(text.length / 4) * 4, "=");
  return Uint8Array.from(atob(padded), (character) => character.charCodeAt(0));
}

function isIos(): boolean {
  return /iPhone|iPad|iPod/.test(navigator.userAgent) || (navigator.platform === "MacIntel" && navigator.maxTouchPoints > 1);
}

function isHomeScreenApp(): boolean {
  return window.matchMedia("(display-mode: standalone)").matches || (navigator as { standalone?: boolean }).standalone === true;
}

/** Why this page cannot get push, or null. On iOS, push exists only for an app added to the Home Screen. */
function unsupportedReason(): Extract<PushState, { kind: "unsupported" }>["why"] | null {
  if (!window.isSecureContext) return "insecure";
  if (isIos() && !isHomeScreenApp()) return "ios-home-screen";
  if (!("serviceWorker" in navigator) || !("PushManager" in window) || !("Notification" in window)) return "browser";
  return null;
}

/** The service worker of the page; null in the dev server, which has none. */
async function registration(): Promise<ServiceWorkerRegistration | null> {
  if (!(await navigator.serviceWorker.getRegistration())) return null;
  const timeout = new Promise<null>((resolve) => setTimeout(resolve, WORKER_READY_TIMEOUT_MS, null));
  return Promise.race([navigator.serviceWorker.ready, timeout]);
}

function adapt(subscription: PushSubscription): BrowserSubscription {
  return {
    endpoint: subscription.endpoint,
    serverKey: toBase64Url(subscription.options.applicationServerKey),
    keys: { p256dh: toBase64Url(subscription.getKey("p256dh")), auth: toBase64Url(subscription.getKey("auth")) },
    unsubscribe: () => subscription.unsubscribe(),
  };
}

const browser: PushDeps = {
  permission: () => Notification.permission,
  requestPermission: () => Notification.requestPermission(),
  loadConfig: () => api.get<PushConfig>("/me/push/config"),
  getSubscription: async () => {
    const subscription = await (await registration())?.pushManager.getSubscription();
    return subscription ? adapt(subscription) : null;
  },
  subscribe: async (serverKey) => {
    const worker = await registration();
    if (!worker) throw new Error("Push notifications need the installed app files, which this page does not have.");
    return adapt(await worker.pushManager.subscribe({ userVisibleOnly: true, applicationServerKey: fromBase64Url(serverKey) }));
  },
  putSubscription: (body) => api.put<{ id: string }>("/me/push-subscriptions", body),
};

let state: PushState | null = null;
const listeners = new Set<() => void>();

function current(): PushState {
  if (!state) {
    const why = unsupportedReason();
    state = why ? { kind: "unsupported", why } : { kind: "checking" };
  }
  return state;
}

function setState(next: PushState) {
  state = next;
  listeners.forEach((listener) => listener());
}

export function usePushState(): PushState {
  return useSyncExternalStore(
    (listener) => {
      listeners.add(listener);
      return () => listeners.delete(listener);
    },
    current,
  );
}

/** Confirms this browser's subscription to the server; the page does it once per load and the settings again when they open. */
export async function refreshPush(): Promise<void> {
  if (current().kind === "unsupported") return;
  setState(await repairSubscription(browser));
}

/** The button of the settings. */
export async function enablePush(): Promise<void> {
  setState(await turnOnPush(browser));
}

/**
 * Takes this browser out of the push service and the server's list, without a tombstone (the
 * browser removes itself). The server row goes first while the session lives; failing that, the
 * subscription still ends here, and the push service's 404 or 410 deletes the row at the next
 * message.
 */
export async function disablePush(): Promise<void> {
  const subscription = await browser.getSubscription();
  const now = current();
  if (now.kind === "on") await api.delete(`/me/push-subscriptions/${now.id}?self=1`).catch(() => undefined);
  await subscription?.unsubscribe();
  setState({ kind: "off" });
}

/**
 * Logging out leaves nothing of this account in the browser: before the session ends, its
 * subscription is deleted and unsubscribed, so that the next person on the computer is not shown
 * its notifications. Another account's subscription (kind "taken") is not ours to end. Never
 * holds the logout up for long.
 */
export async function leavePushForLogout(): Promise<void> {
  if (current().kind !== "on") return;
  const timeout = new Promise<void>((resolve) => setTimeout(resolve, LOGOUT_TIMEOUT_MS));
  await Promise.race([disablePush().catch(() => undefined), timeout]);
}
