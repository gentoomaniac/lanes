/**
 * Lists that are paged backwards from the newest entry (comments, replies) are refetched as
 * their newest page. Entries the user loaded further back stay in front of it: they are those
 * of the current list that come before the first entry the fresh page shares with it.
 */
export function withOlderKept<T extends { id: string }>(current: T[], fresh: T[]): T[] {
  const freshIds = new Set(fresh.map((item) => item.id));
  const firstShared = current.findIndex((item) => freshIds.has(item.id));
  return firstShared > 0 ? [...current.slice(0, firstShared), ...fresh] : fresh;
}
