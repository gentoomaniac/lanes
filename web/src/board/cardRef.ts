import { isId } from "../ids.ts";

// A card that moved to another board keeps working under its old address: /b/LT/149 after the
// card became SL-123 (see "Moving cards between boards" in docs/design.md). The page cannot know
// from the address which board the card is on, so a card address is looked up before the board
// of its address is opened, and an address that names the wrong board becomes the id form of the
// right one, which BoardPage then turns into the slug form for members.

/** An address that carries a card, by the form of its board segment and card token. */
export type CardAddress =
  | { form: "slug-number"; segment: string; number: string } // /b/LT/149
  | { form: "id-number"; boardId: string; number: string } // /b/<id>/149 and /b/<id>/c/149
  | { form: "id-card"; boardId: string; cardId: string }; // /b/<id>/c/<id>, a permalink

/** The card an address names, or null for an address without one (the board, its settings). */
export function cardAddressOf(pathname: string): CardAddress | null {
  const match = /^\/b\/([^/]+)\/(c\/)?([^/]+)\/?$/.exec(pathname);
  if (!match) return null;
  const [, segment, cardPrefix, token] = match;
  if (/^\d+$/.test(token)) return isId(segment) ? { form: "id-number", boardId: segment, number: token } : { form: "slug-number", segment, number: token };
  if (cardPrefix && isId(token) && isId(segment)) return { form: "id-card", boardId: segment, cardId: token };
  return null;
}

/** The board segment of a board address (/b/LT, /b/LT/149, /b/<id>/settings), or null for any other address. */
export const boardSegmentOf = (pathname: string): string | null => /^\/b\/([^/]+)/.exec(pathname)?.[1] ?? null;

/** The API path that tells which card the address names and where it is. */
export function cardLookupPath(address: CardAddress): string {
  switch (address.form) {
    case "slug-number":
      return `/refs/${encodeURIComponent(`${address.segment}-${address.number}`)}`;
    case "id-number":
      return `/refs/${address.number}?board_id=${address.boardId}`;
    case "id-card":
      return `/cards/${address.cardId}`;
  }
}

/** What the lookup of a card address answers: GET /api/refs/... or GET /api/cards/{id}. */
export type CardLookupAnswer = { board_id: string; slug: string; card: { id: string } | null } | { board_id: string; id: string };

/** The id form of a card address, which every reader of the card may open. */
export const cardIdPath = (boardId: string, cardId: string) => `/b/${boardId}/c/${cardId}`;

function isOnBoardOfAddress(address: CardAddress, found: CardLookupAnswer): boolean {
  if (address.form === "slug-number") return "slug" in found && found.slug.toLowerCase() === address.segment.toLowerCase();
  return found.board_id === address.boardId;
}

/**
 * Where an address that names the wrong board has to go: the id form of the card on the board it
 * is on, or null when the address is right.
 */
export function movedCardPath(address: CardAddress, found: CardLookupAnswer): string | null {
  const cardId = "card" in found ? found.card?.id : found.id;
  if (!cardId || isOnBoardOfAddress(address, found)) return null;
  return cardIdPath(found.board_id, cardId);
}
