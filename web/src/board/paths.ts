import { isId } from "../ids.ts";
import type { BoardRole } from "../types";

// Addresses of boards and cards. People with a role on a board see its slug and the card numbers
// (/b/LT/42); everybody else keeps the ids, because a slug or number lookup is for members only
// (see "Card numbers and board slugs" in docs/design.md).

/** Whether the role is a membership; a reader merely may read a world or instance board. */
const hasRole = (role: BoardRole | undefined) => role !== undefined && role !== "reader";

/** The board's address segment for the role the viewer has on it. */
export const boardSegment = (board: { id: string; slug: string }, role: BoardRole | undefined) => (hasRole(role) ? board.slug : board.id);

export const boardPath = (board: { id: string; slug: string }, role: BoardRole | undefined) => `/b/${boardSegment(board, role)}`;

/** The pages of one board's settings; without a section the first one the user may see opens. */
export const boardSettingsPath = (board: { id: string; slug: string }, role: BoardRole | undefined, section = "") =>
  `${boardPath(board, role)}/settings${section && `/${section}`}`;

export const cardPath = (board: { id: string; slug: string }, card: { id: string; number: number }, role: BoardRole | undefined) =>
  hasRole(role) ? `/b/${board.slug}/${card.number}` : `/b/${board.id}/c/${card.id}`;

/** The address of a card from its reference (LT-42), for a viewer known to have a role on its board. */
export const memberCardPath = (ref: string) => `/b/${ref.replace("-", "/")}`;

/** The short form of a card address, as in /LT-42: a slug, a dash and a number, in any case. */
export const SHORT_REF = /^([a-z][a-z0-9]{1,9})-(\d+)$/i;

/**
 * What the address of an open board becomes for a viewer with a role: the board's own slug (also
 * for an id, an old slug or another case), and a card by its number. Returns the pathname
 * unchanged when it is no board address or has no better form.
 */
export function canonicalBoardPath(pathname: string, board: { slug: string }, cards: { id: string; number: number }[]): string {
  const match = /^\/b\/[^/]+(\/.*)?$/.exec(pathname);
  if (!match) return pathname;
  const rest = match[1] ?? "";
  const cardToken = /^\/c\/([^/]+)\/?$/.exec(rest)?.[1];
  let number: number | string | undefined;
  if (cardToken && isId(cardToken)) number = cards.find((card) => card.id === cardToken)?.number;
  else if (cardToken && /^\d+$/.test(cardToken)) number = cardToken;
  return `/b/${board.slug}${number === undefined ? rest : `/${number}`}`;
}
