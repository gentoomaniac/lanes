import { useEffect, useState } from "react";
import { api } from "../api";
import type { SearchResult } from "../types";

const SEARCH_DEBOUNCE_MS = 250;

/** Cards matching the query (see GET /api/search), or null while there is nothing to show yet. */
export function useCardSearch(query: string): SearchResult[] | null {
  const [results, setResults] = useState<SearchResult[] | null>(null);

  useEffect(() => {
    const trimmed = query.trim();
    if (!trimmed) {
      setResults(null);
      return;
    }
    // A slow response for an older query must not replace the results of the current one.
    let isStale = false;
    const timer = setTimeout(() => {
      api.get<SearchResult[]>(`/search?q=${encodeURIComponent(trimmed)}`).then(
        (found) => !isStale && setResults(found),
        () => !isStale && setResults([]),
      );
    }, SEARCH_DEBOUNCE_MS);
    return () => {
      isStale = true;
      clearTimeout(timer);
    };
  }, [query]);

  return results;
}
