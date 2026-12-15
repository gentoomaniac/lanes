import { askWorker } from "./offlineSaving";

// A logout that could not reach the server (offline) leaves the session cookie valid. Until the
// server has ended it, the app acts as logged out and sends nothing else that is authenticated.
// The state is kept in localStorage, told to the other tabs, and kept by the service worker, which
// also refuses to answer API reads meanwhile (see "Offline reading" in docs/design.md).

const STORAGE_KEY = "lanes-pending-logout";
/** What the service worker answers while a logout is pending. */
export const LOGGING_OUT_ERROR = "Logging out";

let isPending = readStored();
const listeners = new Set<(isPending: boolean) => void>();
const channel = typeof BroadcastChannel === "undefined" ? null : new BroadcastChannel("lanes-logout");

function readStored(): boolean {
  try {
    return localStorage.getItem(STORAGE_KEY) !== null;
  } catch {
    return false;
  }
}

function change(value: boolean) {
  isPending = value;
  listeners.forEach((listener) => listener(value));
}

if (channel) channel.onmessage = (event) => change(event.data);
window.addEventListener("storage", (event) => {
  if (event.key === STORAGE_KEY) change(event.newValue !== null);
});

export function isLogoutPending(): boolean {
  return isPending;
}

/** Calls listener when another tab starts or ends a logout. */
export function onLogoutPendingChange(listener: (isPending: boolean) => void): () => void {
  listeners.add(listener);
  return () => listeners.delete(listener);
}

/** Returns whether the state is kept somewhere that survives a restart: if not, the logout is only as good as this page. */
export async function setLogoutPending(value: boolean): Promise<boolean> {
  isPending = value;
  let isStored = false;
  try {
    if (value) localStorage.setItem(STORAGE_KEY, "1");
    else localStorage.removeItem(STORAGE_KEY);
    isStored = true;
  } catch {
    // the worker may still hold it
  }
  channel?.postMessage(value);
  return (await askWorker({ type: "logout-pending", isPending: value })) || isStored;
}
