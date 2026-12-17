/** Begins a request; see newestRequestGuard. */
export interface RequestGuard {
  (): () => boolean;
  /**
   * Notes the moment without beginning a request, so that no earlier request becomes outdated.
   * The function it returns tells whether no request has begun since: for a change of one's own
   * that is sent and answered while the resource is fetched again meanwhile.
   */
  mark: () => () => boolean;
}

/**
 * Guards a resource that is fetched again and again (board, card, thread) against answers that
 * arrive out of order: call the returned function when sending a request, and apply the answer
 * only if the function it gave back still returns true, i.e. no newer request was sent since.
 */
export function newestRequestGuard(): RequestGuard {
  let latest = 0;
  const begin = () => {
    const mine = ++latest;
    return () => mine === latest;
  };
  begin.mark = () => {
    const at = latest;
    return () => at === latest;
  };
  return begin;
}

/** The same per key. */
export interface KeyedRequestGuard {
  (key: string): () => boolean;
  mark: (key: string) => () => boolean;
  /**
   * Notes the moment for all keys at once. The function it returns tells whether a request
   * for the key has begun since, also for a key that had none before.
   */
  since: () => (key: string) => boolean;
}

/**
 * The same for requests per key (a message id): a newer request for a key outdates older ones
 * for that key only.
 */
export function newestRequestPerKeyGuard(): KeyedRequestGuard {
  const guards = new Map<string, RequestGuard>();
  const guardOf = (key: string) => {
    let guard = guards.get(key);
    if (!guard) {
      guard = newestRequestGuard();
      guards.set(key, guard);
    }
    return guard;
  };
  // Counts the requests of all keys, and the count of each key's latest, for `since`.
  let begins = 0;
  const lastBegin = new Map<string, number>();
  const begin = (key: string) => {
    lastBegin.set(key, ++begins);
    return guardOf(key)();
  };
  begin.mark = (key: string) => guardOf(key).mark();
  begin.since = () => {
    const at = begins;
    return (key: string) => (lastBegin.get(key) ?? 0) > at;
  };
  return begin;
}
