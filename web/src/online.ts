import { useSyncExternalStore } from "react";

// Whether the server can be reached, see "Offline reading" in docs/design.md. Offline, the service
// worker answers reads from what the user has seen before, and the app turns read-only.

/** A connection that drops for less than this is not shown as offline. */
const OFFLINE_DEBOUNCE_MS = 2000;
/** While offline the server is probed this often. */
const PROBE_INTERVAL_MS = 5000;

interface Online {
  isOffline: boolean;
  /** When the answers from the service worker's saved data were fetched, to say how old the page is; null while none was used. */
  cachedAt: Date | null;
}

let state: Online = { isOffline: !navigator.onLine, cachedAt: null };
const listeners = new Set<() => void>();

function update(patch: Partial<Online>) {
  state = { ...state, ...patch };
  // Pages without the top bar, like the login, show nothing of this, but styles and tests can tell.
  document.documentElement.toggleAttribute("data-offline", state.isOffline);
  listeners.forEach((listener) => listener());
}

export function useOnline(): Online {
  return useSyncExternalStore(
    (listener) => {
      listeners.add(listener);
      return () => listeners.delete(listener);
    },
    () => state,
  );
}

/** For code outside React: is the app offline right now (writes are refused then)? */
export function isOffline(): boolean {
  return state.isOffline;
}

let probeSoon: () => void = () => {};

/** A request failed without an answer, or a live stream dropped: the connection is checked soon. */
export function reportNetworkFailure() {
  probeSoon();
}

/** Starts watching the connection; called once, when the app starts. */
export function watchConnection() {
  let probeTimer: ReturnType<typeof setTimeout> | undefined;
  update({});

  const probe = async () => {
    clearTimeout(probeTimer);
    probeTimer = undefined;
    const isReachable = await fetch("/api/healthz", { cache: "no-store" }).then(
      (response) => response.ok,
      () => false,
    );
    if (!isReachable) {
      update({ isOffline: true });
      probeTimer = setTimeout(() => void probe(), PROBE_INTERVAL_MS);
    } else if (state.isOffline) {
      // The live stream reconnects by itself and the board refetches. A page that showed saved
      // data has nothing else to go by, so it starts over; one that did not keeps what the user is
      // typing (a server restart must not cost a draft).
      if (state.cachedAt) location.reload();
      else update({ isOffline: false });
    }
  };
  probeSoon = () => {
    if (probeTimer === undefined) probeTimer = setTimeout(() => void probe(), OFFLINE_DEBOUNCE_MS);
  };

  window.addEventListener("offline", probeSoon);
  window.addEventListener("online", () => void probe());
  navigator.serviceWorker?.addEventListener("message", (event) => {
    if (event.data?.type !== "served-from-cache") return;
    const servedAt = new Date(event.data.cachedAt);
    update({ cachedAt: state.cachedAt && state.cachedAt > servedAt ? state.cachedAt : servedAt });
    probeSoon();
  });
  if (state.isOffline) probeSoon();
}
