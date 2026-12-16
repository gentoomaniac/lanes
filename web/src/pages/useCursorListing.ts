import { useCallback, useEffect, useMemo, useState } from "react";
import { api, errorMessage } from "../api";
import { newestRequestGuard } from "../newestRequest";

const FILTER_DEBOUNCE_MS = 250;

/**
 * A filtered list that pages forward with a cursor (the admin's boards, the audit log). `path`
 * is the endpoint with the filters in its query; the first page loads a moment after it stopped
 * changing, `loadMore` appends the next one. `itemsOf` picks the items out of a page and must be
 * the same function on every render (define it outside the component).
 *
 * Only the newest request may fill the list. A change of the filters outdates the answer to the
 * old ones at once, not only when the debounced request starts, and hides "load more", whose
 * cursor belongs to the old filters.
 */
export function useCursorListing<T, Page extends { next_cursor: string | null }>(path: string, itemsOf: (page: Page) => T[]) {
  const [items, setItems] = useState<T[]>([]);
  const [nextCursor, setNextCursor] = useState<string | null>(null);
  const [error, setError] = useState("");
  const [isLoading, setIsLoading] = useState(true);
  const beginRequest = useMemo(newestRequestGuard, []);

  const load = useCallback(
    async (cursor: string | null) => {
      const isNewest = beginRequest();
      setIsLoading(true);
      try {
        const page = await api.get<Page>(cursor ? `${path}${path.includes("?") ? "&" : "?"}cursor=${encodeURIComponent(cursor)}` : path);
        if (!isNewest()) return;
        setItems((current) => (cursor ? [...current, ...itemsOf(page)] : itemsOf(page)));
        setNextCursor(page.next_cursor);
        setError("");
      } catch (problem) {
        if (isNewest()) setError(errorMessage(problem));
      } finally {
        if (isNewest()) setIsLoading(false);
      }
    },
    [path, itemsOf, beginRequest],
  );

  useEffect(() => {
    beginRequest();
    setIsLoading(true);
    const timer = setTimeout(() => void load(null), FILTER_DEBOUNCE_MS);
    return () => clearTimeout(timer);
  }, [load, beginRequest]);

  const loadMore = () => {
    if (nextCursor) void load(nextCursor);
  };

  /** Changes the loaded items, e.g. after an admin changed or deleted one. */
  const update = (change: (items: T[]) => T[]) => setItems(change);

  return { items, nextCursor, error, setError, isLoading, loadMore, update };
}
