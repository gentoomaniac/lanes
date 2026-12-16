import type { ActivityItem, ActivityPage } from "../../types";

/**
 * The feed after a refetch of its newest page: the older pages already loaded stay behind it,
 * except what is gone from the newest page's range (deleted comments). When the server now
 * serves another view (changes included or not, after a role change), the loaded pages do not
 * belong to it and only the fresh page stays. `wasIncluded` is what the last answer said, null
 * before the first.
 */
export function refreshedFeed(current: ActivityItem[], page: ActivityPage, wasIncluded: boolean | null): ActivityItem[] {
  const oldestFresh = page.items[page.items.length - 1];
  const isSameView = wasIncluded === null || wasIncluded === page.changes_included;
  if (!isSameView || !page.has_more || !oldestFresh) return page.items;
  const known = new Set(page.items.map((item) => item.id));
  const older = current.filter((item) => !known.has(item.id) && Date.parse(item.created_at) <= Date.parse(oldestFresh.created_at));
  return [...page.items, ...older];
}

/** The feed with an older page added; an event refetch meanwhile may already hold some of its items. */
export function olderFeed(current: ActivityItem[], page: ActivityPage): ActivityItem[] {
  const known = new Set(current.map((item) => item.id));
  return [...current, ...page.items.filter((item) => !known.has(item.id))];
}
