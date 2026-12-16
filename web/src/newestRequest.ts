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
