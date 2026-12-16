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

/** A list paged backwards from its newest entry, with whether still older entries exist. */
export interface BackwardPages<T> {
  items: T[];
  hasOlder: boolean;
}

/**
 * The list after its newest page was fetched again. When older entries stay in front of the page,
 * the page says nothing about whether even older ones exist, so the list keeps its own answer.
 */
export function withNewestPage<T extends { id: string }>(current: BackwardPages<T> | null, page: BackwardPages<T>): BackwardPages<T> {
  if (!current) return page;
  const items = withOlderKept(current.items, page.items);
  return { items, hasOlder: items.length > page.items.length ? current.hasOlder : page.hasOlder };
}

/** The list after an older page was loaded: entries that a refetch brought in meanwhile are not repeated. */
export function withOlderPage<T extends { id: string }>(current: BackwardPages<T> | null, page: BackwardPages<T>): BackwardPages<T> {
  const known = new Set((current?.items ?? []).map((item) => item.id));
  return { items: [...page.items.filter((item) => !known.has(item.id)), ...(current?.items ?? [])], hasOlder: page.hasOlder };
}
