import { isId } from "../ids.ts";

/** A board address segment (a slug) and the id it was resolved to. */
export interface KnownBoard {
  slug: string;
  boardId: string;
}

/**
 * The id a slug segment already names, so that no lookup is needed: the one BoardPage left in the
 * state of its own address change (trusted only for the slug it names), else the one resolved
 * before for the same slug. Another slug is a new lookup.
 */
export function knownBoardId(segment: string, state: unknown, known: KnownBoard | null): string | undefined {
  const slug = segment.toLowerCase();
  const hint = state as { boardId?: string; boardSlug?: string } | null;
  if (hint?.boardSlug?.toLowerCase() === slug && hint.boardId) return hint.boardId;
  return known?.slug === slug ? known.boardId : undefined;
}

/**
 * Whether the address change that carries this state came from the app, which looked the board and
 * its card up already: BoardPage leaves the id of the board it resolved in the state of its own
 * replacements (the slug's id for a slug segment, the board's own id for an id segment). A card
 * address that arrives this way needs no lookup of where the card is.
 */
export function isBoardResolved(segment: string, state: unknown): boolean {
  const hint = state as { boardId?: string } | null;
  return isId(segment) ? hint?.boardId === segment : knownBoardId(segment, state, null) !== undefined;
}

export const toKnownBoard = (segment: string, boardId: string): KnownBoard => ({ slug: segment.toLowerCase(), boardId });
