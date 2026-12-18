import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { api, errorMessage } from "../../api";
import { newestRequestGuard } from "../../newestRequest";
import { olderFeed, refreshedFeed, type Feed, type FeedItem, type FeedPage } from "./activityFeed";
import { ApiError } from "../../httpResult";

/** What went wrong; `status` is the HTTP status when the server answered. */
interface FeedError {
  message: string;
  status?: number;
}

const feedError = (problem: unknown): FeedError => ({ message: errorMessage(problem), status: problem instanceof ApiError ? problem.status : undefined });

const NO_ITEMS: Feed<never> = { items: [], hasOlder: false };

/**
 * A feed of the card's, the board's or the user's activity, newest first, read from `path` (an
 * endpoint answering with a FeedPage, query included). `refresh` fetches the newest page again
 * and keeps the older ones already loaded; what triggers it (events, a debounce) is up to the
 * caller. While `isPaused` (offline) nothing is fetched. A failure ends up in `error`, null
 * again after the next answer; only the newest request may report one. Each failure is a new
 * object, so a caller that reacts to `error` sees a repeated identical message too.
 */
export function useActivityFeed<T extends FeedItem>(path: string, isPaused = false) {
  const [feed, setFeed] = useState<Feed<T>>(NO_ITEMS);
  const [isLoading, setIsLoading] = useState(true);
  const [isLoadingOlder, setIsLoadingOlder] = useState(false);
  const [error, setError] = useState<FeedError | null>(null);
  const beginRequest = useMemo(newestRequestGuard, []);
  // What the server's last answer said about recorded changes: a role change flips it. Null for
  // feeds without that field and before the first answer.
  const changesIncluded = useRef<boolean | null>(null);
  // Tells a load of older items that the path switched the feed meanwhile.
  const currentPath = useRef(path);
  currentPath.current = path;

  const refresh = useCallback(async () => {
    if (isPaused) {
      setIsLoading(false);
      return;
    }
    const isNewest = beginRequest();
    try {
      const page = await api.get<FeedPage<T>>(path);
      if (!isNewest()) return;
      const wasIncluded = changesIncluded.current;
      changesIncluded.current = page.changes_included ?? null;
      setError(null);
      setFeed((current) => refreshedFeed(current, page, wasIncluded));
    } catch (problem) {
      if (isNewest()) setError(feedError(problem));
    } finally {
      if (isNewest()) setIsLoading(false);
    }
  }, [beginRequest, path, isPaused]);

  useEffect(() => {
    setFeed(NO_ITEMS);
    setIsLoading(true);
    changesIncluded.current = null;
    void refresh();
  }, [refresh]);

  const loadOlder = async () => {
    const oldest = feed.items[feed.items.length - 1];
    if (!oldest) return;
    setIsLoadingOlder(true);
    try {
      // The time lets the server continue even when the oldest item was deleted meanwhile.
      const cursor = `before=${oldest.id}&before_at=${encodeURIComponent(oldest.created_at)}`;
      const page = await api.get<FeedPage<T>>(`${path}${path.includes("?") ? "&" : "?"}${cursor}`);
      // Not for a feed that was switched, or whose view changed (role) while this was on its way.
      if (currentPath.current !== path || (page.changes_included ?? null) !== changesIncluded.current) return;
      setFeed((current) => olderFeed(current, page));
    } catch (problem) {
      if (currentPath.current === path) setError(feedError(problem));
    } finally {
      setIsLoadingOlder(false);
    }
  };

  /** Changes the loaded items, e.g. after a comment was edited or deleted on this device. */
  const update = (change: (items: T[]) => T[]) => setFeed((current) => ({ ...current, items: change(current.items) }));

  return { items: feed.items, hasOlder: feed.hasOlder, isLoading, isLoadingOlder, error, refresh, loadOlder, update, markRequest: beginRequest.mark };
}
