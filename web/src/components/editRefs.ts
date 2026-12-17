import type { CardTokenRef, CardTokenRefs, SearchResult } from "../types.ts";

const TOKEN = /#card:([0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})/g;
const SHORT_REF = /#([A-Za-z][A-Za-z0-9]{1,9}-\d+)\b/g;

/**
 * The references of one edit of a description or comment. The text stored holds #card:<id>; while
 * it is edited the references the reader can resolve show as #LT-42. Only what came from a token
 * loaded in this edit or from a pick made in it is converted back on save, so anything the user
 * typed (#XY-1) stays text, and a token the reader cannot resolve is kept as it is.
 */
export class EditRefs {
  private readonly byRef = new Map<string, { id: string; info: CardTokenRef }>();

  /** The text to edit: tokens that `refs` resolves become #LT-42. */
  load(stored: string, refs: CardTokenRefs): string {
    return stored.replace(TOKEN, (token, id: string) => {
      const info = refs[id];
      if (!info) return token;
      this.byRef.set(info.ref, { id, info });
      return `#${info.ref}`;
    });
  }

  /** Remembers a card picked in this edit and returns the text to insert for it. */
  pick(card: SearchResult): string {
    this.byRef.set(card.ref, { id: card.id, info: { number: card.number, ref: card.ref, title: card.title, board_id: card.board_id } });
    return `#${card.ref}`;
  }

  /** The text to store: the #LT-42 of this edit's tokens and picks become tokens again. */
  store(edited: string): string {
    return edited.replace(SHORT_REF, (text, ref: string) => {
      const known = this.byRef.get(ref);
      return known ? `#card:${known.id}` : text;
    });
  }

  /** The cards of this edit by id, for showing a preview of the text before it is saved. */
  cards(): CardTokenRefs {
    return Object.fromEntries([...this.byRef.values()].map(({ id, info }) => [id, info]));
  }
}
