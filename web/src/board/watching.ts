import { api } from "../api";

/** Watches or unwatches a card, list or board; watching needs membership of the board. */
export function setWatching(kind: "cards" | "lists" | "boards", id: string, isWatching: boolean): Promise<void> {
  return isWatching ? api.put(`/${kind}/${id}/watch`) : api.delete(`/${kind}/${id}/watch`);
}
