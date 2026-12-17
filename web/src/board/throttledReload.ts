/** The least time between two reloads that overview frames set off. */
export const RELOAD_INTERVAL_MS = 2000;

/** How often a page reloads when the server cannot follow its user's boards (a "suspended" frame). */
export const FALLBACK_INTERVAL_MS = 60_000;

export interface ThrottledReload {
  /** Asks for a reload: at once if the last one is long enough ago, else one merged reload after the pause. */
  request: () => void;
  /** Tells the reload that the page may be visible now; a reload that was asked for meanwhile runs. */
  pageShown: () => void;
  /** Reloads every FALLBACK_INTERVAL_MS from now on, for a stream that cannot follow the boards. */
  pollInstead: () => void;
  /** Ends pollInstead: the stream follows the boards again. */
  stopPolling: () => void;
  stop: () => void;
}

/**
 * Throttles the reloads that frames of an overview stream ask for: the first runs at once (leading
 * edge), the ones within the next RELOAD_INTERVAL_MS merge into a single run after that (trailing
 * edge). A hidden page only remembers that it is stale and reloads when it is shown.
 */
export function throttleReload(reload: () => void, isHidden: () => boolean): ThrottledReload {
  let lastRunAt = -Infinity;
  let isStale = false;
  let timer: ReturnType<typeof setTimeout> | undefined;
  let poller: ReturnType<typeof setInterval> | undefined;

  function run() {
    timer = undefined;
    if (isHidden()) {
      isStale = true;
      return;
    }
    isStale = false;
    lastRunAt = Date.now();
    reload();
  }

  function request() {
    isStale = true;
    if (isHidden() || timer !== undefined) return;
    const wait = lastRunAt + RELOAD_INTERVAL_MS - Date.now();
    if (wait <= 0) run();
    else timer = setTimeout(run, wait);
  }

  return {
    request,
    pageShown: () => {
      if (isStale) request();
    },
    pollInstead: () => {
      clearInterval(poller);
      poller = setInterval(request, FALLBACK_INTERVAL_MS);
    },
    stopPolling: () => clearInterval(poller),
    stop: () => {
      clearTimeout(timer);
      clearInterval(poller);
    },
  };
}
