import type { SearchResult } from "../types";
import { useDebouncedSearch } from "./useDebouncedSearch";

/**
 * Cards matching the query (see GET /api/search), or null while there is nothing to show yet.
 * With includePublic the cards of instance and world boards the user only reads are searched too.
 */
export function useCardSearch(query: string, includePublic = false): SearchResult[] | null {
  const trimmed = query.trim();
  return useDebouncedSearch<SearchResult>(trimmed ? `/search?q=${encodeURIComponent(trimmed)}${includePublic ? "&include_public=true" : ""}` : null);
}
