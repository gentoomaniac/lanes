import { useEffect, useState } from "react";
import { api } from "../api";

const SEARCH_DEBOUNCE_MS = 250;

/**
 * What the search endpoint `path` (query included) answers once the path has stayed the same for
 * a moment, or null while it is null (nothing typed) and before the first answer. A failed search
 * shows no results.
 */
export function useDebouncedSearch<T>(path: string | null): T[] | null {
  const [results, setResults] = useState<T[] | null>(null);

  useEffect(() => {
    if (!path) {
      setResults(null);
      return;
    }
    // A slow response for an older query must not replace the results of the current one.
    let isStale = false;
    const timer = setTimeout(() => {
      api.get<T[]>(path).then(
        (found) => !isStale && setResults(found),
        () => !isStale && setResults([]),
      );
    }, SEARCH_DEBOUNCE_MS);
    return () => {
      isStale = true;
      clearTimeout(timer);
    };
  }, [path]);

  return results;
}
