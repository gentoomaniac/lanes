import { createContext, useContext, useEffect, useMemo, useState, type ReactNode } from "react";

// Whether the server can be reached, see "Offline reading" in docs/design.md. Offline, the service
// worker answers reads from what the user has seen before, and the app turns read-only.

/** A connection that drops for less than this is not shown as offline. */
const OFFLINE_DEBOUNCE_MS = 2000;
/** While offline the server is probed this often. */
const PROBE_INTERVAL_MS = 5000;

interface Online {
  isOffline: boolean;
  /** When the cached answers that the service worker gave were fetched, to say how old the page is. */
  cachedAt: Date | null;
}

const OnlineContext = createContext<Online>({ isOffline: false, cachedAt: null });

export function useOnline(): Online {
  return useContext(OnlineContext);
}

// The API wrapper is not a component, so it asks and tells through these.
let isOfflineNow = false;
let onNetworkFailure: () => void = () => {};

/** For code outside React: is the app offline right now (writes are refused then)? */
export function isOffline(): boolean {
  return isOfflineNow;
}

/** A request failed without an answer, or a live stream dropped: the provider checks the connection. */
export function reportNetworkFailure() {
  onNetworkFailure();
}

export function OnlineProvider({ children }: { children: ReactNode }) {
  const [isOfflineState, setIsOffline] = useState(!navigator.onLine);
  const [cachedAt, setCachedAt] = useState<Date | null>(null);
  isOfflineNow = isOfflineState;

  // Pages without the top bar, like the login, show nothing of this, but styles and tests can tell.
  useEffect(() => {
    document.documentElement.toggleAttribute("data-offline", isOfflineState);
  }, [isOfflineState]);

  useEffect(() => {
    let probeTimer: ReturnType<typeof setTimeout> | undefined;
    let wasOffline = !navigator.onLine;

    const probe = async () => {
      clearTimeout(probeTimer);
      probeTimer = undefined;
      const isReachable = await fetch("/api/healthz", { cache: "no-store" }).then(
        (response) => response.ok,
        () => false,
      );
      if (isReachable && wasOffline) {
        // A reload refetches everything and reopens the live stream.
        location.reload();
      } else if (!isReachable) {
        wasOffline = true;
        setIsOffline(true);
        probeTimer = setTimeout(() => void probe(), PROBE_INTERVAL_MS);
      }
    };
    const probeSoon = () => {
      if (probeTimer === undefined) probeTimer = setTimeout(() => void probe(), OFFLINE_DEBOUNCE_MS);
    };

    onNetworkFailure = probeSoon;
    const onBrowserOnline = () => void probe();
    const onWorkerMessage = (event: MessageEvent) => {
      if (event.data?.type !== "served-from-cache") return;
      const servedAt = new Date(event.data.cachedAt);
      setCachedAt((latest) => (latest && latest > servedAt ? latest : servedAt));
      probeSoon();
    };
    window.addEventListener("offline", probeSoon);
    window.addEventListener("online", onBrowserOnline);
    navigator.serviceWorker?.addEventListener("message", onWorkerMessage);
    if (wasOffline) probeSoon();
    return () => {
      clearTimeout(probeTimer);
      onNetworkFailure = () => {};
      window.removeEventListener("offline", probeSoon);
      window.removeEventListener("online", onBrowserOnline);
      navigator.serviceWorker?.removeEventListener("message", onWorkerMessage);
    };
  }, []);

  const online = useMemo(() => ({ isOffline: isOfflineState, cachedAt }), [isOfflineState, cachedAt]);
  return <OnlineContext.Provider value={online}>{children}</OnlineContext.Provider>;
}
