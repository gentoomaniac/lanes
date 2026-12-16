import { useSyncExternalStore } from "react";
import { entryScriptOf, withReloadAttempt } from "./entryScript";
import { isLogoutPending } from "./pendingLogout";

// Whether the server can be reached, see "Offline reading" in docs/design.md. Offline, the service
// worker answers reads from what the user has seen before, and the app turns read-only.

/** A connection that drops for less than this is not shown as offline. */
const OFFLINE_DEBOUNCE_MS = 2000;
/** While offline the server is probed this often. */
const PROBE_INTERVAL_MS = 5000;
// Probes run one at a time, so a fetch that hangs (a half-open connection after sleep) must not
// hold the next ones back for the browser's own minutes-long timeout.
const PROBE_TIMEOUT_MS = 5000;

interface Online {
  isOffline: boolean;
  /** When the answers from the service worker's saved data were fetched, to say how old the page is; null while none was used. */
  cachedAt: Date | null;
  /**
   * Counts the times the connection came back after a read had failed. The routed page is keyed
   * by it, so it starts over and reads again what it lacks.
   */
  connectionEpoch: number;
}

let state: Online = { isOffline: !navigator.onLine, cachedAt: null, connectionEpoch: 0 };
/** A read failed without an answer and nothing has been read again since. */
let hasMissedRead = false;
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
export function reportNetworkFailure({ isRead = false } = {}) {
  hasMissedRead ||= isRead;
  probeSoon();
}

const RELOADED_FOR_KEY = "lanes-reloaded-for";

/**
 * Whether the server now serves another build than the one this page runs. Only the app's own
 * page counts (no error answer, no redirect, the app marker), and a build is reloaded for once
 * per tab: a proxy that rewrites pages, or servers of a rolling deploy that alternate, must not
 * make the page reload in a loop. Any failure (a truncated body, no storage to bound the reload)
 * means no. Returns what to store as the attempts once the reload really happens, or null.
 */
async function newBuildAttempts(): Promise<string[] | null> {
  try {
    const running = document.querySelector("script[type=module][src]")?.getAttribute("src");
    const response = await fetch("/", { cache: "no-store", credentials: "omit", redirect: "error", signal: AbortSignal.timeout(PROBE_TIMEOUT_MS) });
    if (!running || !response.ok || !response.headers.get("Content-Type")?.startsWith("text/html")) return null;
    const served = entryScriptOf(await response.text());
    if (!served || served === running) return null;
    return withReloadAttempt(JSON.parse(sessionStorage.getItem(RELOADED_FOR_KEY) ?? "[]"), served);
  } catch {
    return null;
  }
}

/** Reloads for the build; false when the attempt could not be stored (the reload would be unbounded). */
function reloadForBuild(attempts: string[]): boolean {
  try {
    sessionStorage.setItem(RELOADED_FOR_KEY, JSON.stringify(attempts));
  } catch {
    return false;
  }
  location.reload();
  return true;
}

/** Starts watching the connection; called once, when the app starts. */
export function watchConnection() {
  let probeTimer: ReturnType<typeof setTimeout> | undefined;
  update({});

  // One probe at a time: a request that comes meanwhile only asks for another one afterwards, so
  // overlapping probes cannot take over each other's missed reads.
  let isProbing = false;
  let isProbeAgainWanted = false;
  const probe = async () => {
    if (isProbing) {
      isProbeAgainWanted = true;
      return;
    }
    isProbing = true;
    try {
      await probeOnce();
    } finally {
      isProbing = false;
      if (isProbeAgainWanted) {
        isProbeAgainWanted = false;
        void probe();
      }
    }
  };
  const probeOnce = async () => {
    clearTimeout(probeTimer);
    probeTimer = undefined;
    const isReachable = await fetch("/api/healthz", { cache: "no-store", signal: AbortSignal.timeout(PROBE_TIMEOUT_MS) }).then(
      (response) => response.ok,
      () => false,
    );
    if (!isReachable) {
      update({ isOffline: true });
      probeTimer = setTimeout(() => void probe(), PROBE_INTERVAL_MS);
    } else {
      if (!state.isOffline) {
        hasMissedRead = false;
        return;
      }
      // A page that showed saved data has nothing else to go by, and a new build must not run
      // against the new server, so both start over. Not while a logout waits for the server: the
      // page has to stay to finish it, and a reload could lose that it is pending.
      // A logout can start while the build is checked, so that is asked again before reloading,
      // and only then is the attempt stored: a skipped reload must not use the build up.
      const newBuild = isLogoutPending() || state.cachedAt ? null : await newBuildAttempts();
      if (!isLogoutPending()) {
        if (state.cachedAt) return location.reload();
        if (newBuild && reloadForBuild(newBuild)) return;
      }
      // Otherwise the page keeps what the user is typing (a server restart must not cost a draft)
      // and a read that failed during the outage is repeated: the epoch goes up once per outage,
      // never for a read that fails while the server is reachable. The live stream reconnects and
      // resyncs by itself.
      // The missed reads are taken only now: one that failed during the build check counts too.
      const missedRead = hasMissedRead;
      hasMissedRead = false;
      update({ isOffline: false, connectionEpoch: state.connectionEpoch + (missedRead ? 1 : 0) });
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
