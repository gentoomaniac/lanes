import type { SearchResult } from "../types";
import { useDebouncedSearch } from "./useDebouncedSearch";

/** A query that is a bare card number: 42 or #42. */
const NUMBER_QUERY = /^#?\d+$/;

/**
 * Cards matching the query (see GET /api/search), or null while there is nothing to show yet.
 * With includePublic the cards of instance and world boards the user only reads are searched too.
 * A bare card number only means something on one board: with boardId it finds that board's card.
 */
export function useCardSearch(query: string, includePublic = false, boardId?: string): SearchResult[] | null {
  const trimmed = query.trim();
  const board = boardId && NUMBER_QUERY.test(trimmed) ? `&board_id=${boardId}` : "";
  return useDebouncedSearch<SearchResult>(trimmed ? `/search?q=${encodeURIComponent(trimmed)}${includePublic ? "&include_public=true" : ""}${board}` : null);
}
