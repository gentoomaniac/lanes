/** An item of a card's or a board's feed, which are paged the same way. */
export interface FeedItem {
  id: string;
  created_at: string;
}

/** A page of a feed; only the card's has `changes_included`. */
export interface FeedPage<T extends FeedItem> {
  items: T[];
  has_more: boolean;
  changes_included?: boolean;
}

/** The items loaded so far, newest first, and whether older ones exist. */
export interface Feed<T extends FeedItem> {
  items: T[];
  hasOlder: boolean;
}

/**
 * The feed after a refetch of its newest page: the older pages already loaded stay behind it,
 * except what is gone from the newest page's range (deleted comments). When older items stay,
 * the page cannot tell whether still older ones exist and the feed keeps its own answer. When
 * the server now serves another view (changes included or not, after a role change), the loaded
 * pages do not belong to it and only the fresh page stays. `wasIncluded` is what the last
 * answer said, null before the first.
 */
export function refreshedFeed<T extends FeedItem>(current: Feed<T>, page: FeedPage<T>, wasIncluded: boolean | null): Feed<T> {
  const oldestFresh = page.items[page.items.length - 1];
  const isSameView = wasIncluded === null || wasIncluded === page.changes_included;
  if (!isSameView || !page.has_more || !oldestFresh) return { items: page.items, hasOlder: page.has_more };
  const known = new Set(page.items.map((item) => item.id));
  const older = current.items.filter((item) => !known.has(item.id) && Date.parse(item.created_at) <= Date.parse(oldestFresh.created_at));
  return { items: [...page.items, ...older], hasOlder: older.length > 0 ? current.hasOlder : page.has_more };
}

/** The feed with an older page added; an event refetch meanwhile may already hold some of its items. */
export function olderFeed<T extends FeedItem>(current: Feed<T>, page: FeedPage<T>): Feed<T> {
  const known = new Set(current.items.map((item) => item.id));
  return { items: [...current.items, ...page.items.filter((item) => !known.has(item.id))], hasOlder: page.has_more };
}
