/**
 * A freshly fetched page of messages plus those that arrived (event, own send) after the fetch
 * began and so are missing from it, in their arrival order after the page. Message ids are not
 * ordered, so this is the only way to tell them from messages the page no longer holds. An
 * arrived message takes the data the list has of it now, which is at least as new. A message
 * that arrived twice (own send, then its event) is listed once, at its first arrival.
 */
export function withArrived<T extends { id: string }>(page: T[], current: T[], arrived: T[]): T[] {
  const currentById = new Map(current.map((item) => [item.id, item]));
  const pageIds = new Set(page.map((item) => item.id));
  const missing = new Map<string, T>();
  for (const item of arrived) {
    if (!pageIds.has(item.id)) missing.set(item.id, currentById.get(item.id) ?? item);
  }
  return [...page, ...missing.values()];
}

/** The page with each of the messages put in place of the one with its id; those it lacks are not added. */
export function withReplaced<T extends { id: string }>(page: T[], replacements: T[]): T[] {
  const replacementById = new Map(replacements.map((item) => [item.id, item]));
  return page.map((item) => replacementById.get(item.id) ?? item);
}
