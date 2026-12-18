import { api } from "../../api";
import type { BoardView, MoveResult } from "../../types";
import { cardsOfList } from "../model";

// The requests behind the card's quick actions, shared by the card dialog and the card's
// context menu on the board. Each only talks to the server; the callers update their own state.

export function setCardLabel(cardId: string, labelId: string, isSelected: boolean): Promise<unknown> {
  return isSelected ? api.put(`/cards/${cardId}/labels/${labelId}`) : api.delete(`/cards/${cardId}/labels/${labelId}`);
}

export function setCardMember(cardId: string, userId: string, isSelected: boolean): Promise<unknown> {
  return isSelected ? api.put(`/cards/${cardId}/members/${userId}`) : api.delete(`/cards/${cardId}/members/${userId}`);
}

/** Moves the card to the end of the list; the answer says where it ended up and whether the board is stale. */
export async function moveCardToListEnd(card: { id: string; link_count: number }, view: BoardView, listId: string) {
  const index = cardsOfList(view.cards, listId).filter((other) => other.id !== card.id).length;
  const result = await api.post<MoveResult>(`/cards/${card.id}/move`, { list_id: listId, index });
  return {
    // An automation of the list may have sent the card on.
    listId: result.list_id ?? listId,
    position: result.position,
    shouldReloadBoard: result.renumbered || result.automation_ran || card.link_count > 0,
  };
}

/** One way to add a link: a type read from this card's end ("blocks" or "is blocked by"). */
export interface LinkChoice {
  typeId: string;
  direction: "outward" | "inward";
  name: string;
}

export function addCardLink(cardId: string, choice: LinkChoice, otherCardId: string): Promise<unknown> {
  return api.post(`/cards/${cardId}/links`, { link_type_id: choice.typeId, direction: choice.direction, other_card_id: otherCardId });
}
