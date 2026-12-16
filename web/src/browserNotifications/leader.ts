// One tab of the browser shows the desktop notifications, so that several open tabs do not
// show each one several times. The tab that holds a Web Lock is the leader; the lock is
// granted to the next waiting tab when the leader closes or crashes, which needs no messages
// between tabs. See "Browser notifications" in docs/design.md.

const LOCK_NAME = "lanes-browser-notifications";

/**
 * Queues this tab for the leader lock and calls onChange(true) once it holds it and
 * onChange(false) when it lets go. The returned function leaves the queue or gives the lock
 * up. Without Web Locks (an insecure page, an old browser) there is never a leader.
 */
export function electLeader(locks: Pick<LockManager, "request"> | undefined, onChange: (isLeader: boolean) => void): () => void {
  if (!locks) return () => {};
  const abort = new AbortController();
  let release = () => {};
  locks
    .request(LOCK_NAME, { signal: abort.signal }, () => {
      onChange(true);
      return new Promise<void>((resolve) => {
        release = resolve;
      });
    })
    .then(
      () => onChange(false),
      () => {}, // aborted while still waiting: never was the leader
    );
  return () => {
    abort.abort();
    release();
  };
}
