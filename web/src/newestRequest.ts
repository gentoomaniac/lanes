/**
 * Guards a resource that is fetched again and again (board, card, thread) against answers that
 * arrive out of order: call the returned function when sending a request, and apply the answer
 * only if the function it gave back still returns true, i.e. no newer request was sent since.
 */
export function newestRequestGuard(): () => () => boolean {
  let latest = 0;
  return () => {
    const mine = ++latest;
    return () => mine === latest;
  };
}

/**
 * The same for requests per key (a message id): a newer request for a key outdates older ones
 * for that key only.
 */
export function newestRequestPerKeyGuard(): (key: string) => () => boolean {
  const guards = new Map<string, ReturnType<typeof newestRequestGuard>>();
  return (key) => {
    let beginKeyRequest = guards.get(key);
    if (!beginKeyRequest) {
      beginKeyRequest = newestRequestGuard();
      guards.set(key, beginKeyRequest);
    }
    return beginKeyRequest();
  };
}
