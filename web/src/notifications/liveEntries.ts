import type { NotificationEntry } from "./types";

/**
 * A freshly loaded first page, with the entries the stream delivered while it was loading: those
 * of `current` that are newer than the page's first entry and that `matches` the filters now
 * shown. Without them a notification that arrives between the request and its answer is lost.
 */
export function withLiveEntries(page: NotificationEntry[], current: NotificationEntry[] | null, matches: (entry: NotificationEntry) => boolean): NotificationEntry[] {
  const newestLoaded = page[0]?.id ?? 0;
  const live = (current ?? []).filter((entry) => entry.id > newestLoaded && matches(entry));
  return [...live, ...page];
}
