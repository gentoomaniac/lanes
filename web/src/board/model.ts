import type { BoardView, CardDetail, CardSummary, List, Reaction, ReactionCount } from "../types";

// Pure helpers on the board view. Moves are applied locally with the same position rule as the
// server (midpoint between neighbours), so that the optimistic state matches what the server
// stores and no refetch is needed unless the server renumbers.

const POSITION_STEP = 1024;

export function cardsOfList(cards: CardSummary[], listId: string): CardSummary[] {
  return cards.filter((card) => card.list_id === listId).sort((a, b) => a.position - b.position);
}

/** The position an item gets when inserted at index among siblings (already without it). */
function positionAt(siblings: { position: number }[], index: number): number {
  if (siblings.length === 0) return POSITION_STEP;
  if (index <= 0) return siblings[0].position - POSITION_STEP;
  if (index >= siblings.length) return siblings[siblings.length - 1].position + POSITION_STEP;
  return (siblings[index - 1].position + siblings[index].position) / 2;
}

export function moveCardLocally(view: BoardView, cardId: string, listId: string, index: number): BoardView {
  const siblings = cardsOfList(view.cards, listId).filter((card) => card.id !== cardId);
  const position = positionAt(siblings, index);
  return { ...view, cards: view.cards.map((card) => (card.id === cardId ? { ...card, list_id: listId, position } : card)) };
}

export function moveListLocally(view: BoardView, listId: string, index: number): BoardView {
  const siblings = view.lists.filter((list) => list.id !== listId).sort((a, b) => a.position - b.position);
  const position = positionAt(siblings, index);
  return { ...view, lists: view.lists.map((list) => (list.id === listId ? { ...list, position } : list)) };
}

export function sortedLists(lists: List[]): List[] {
  return [...lists].sort((a, b) => a.position - b.position);
}

/** The reactions as the board shows them: no names. */
export function toReactionCounts(reactions: Reaction[]): ReactionCount[] {
  return reactions.map(({ emoji, count, mine }) => ({ emoji, count, mine }));
}

/** The board-view fields of a card detail, for keeping the board in sync with the card dialog. */
export function toSummary(detail: CardDetail): CardSummary {
  return {
    id: detail.id,
    number: detail.number,
    ref: detail.ref,
    list_id: detail.list_id,
    title: detail.title,
    position: detail.position,
    has_description: detail.description !== "",
    due_at: detail.due_at,
    due_complete: detail.due_complete,
    start_at: detail.start_at,
    cover_color: detail.cover_color,
    archived: detail.archived,
    is_template: detail.is_template,
    marker: detail.marker,
    label_ids: detail.labels.map((label) => label.id),
    member_ids: detail.members.map((member) => member.user_id),
    checklist_total: detail.checklists.reduce((sum, checklist) => sum + checklist.items.length, 0),
    checklist_done: detail.checklists.reduce((sum, checklist) => sum + checklist.items.filter((item) => item.done).length, 0),
    comment_count: detail.comment_count,
    attachment_count: detail.attachments.length,
    cover_attachment_id: detail.cover_attachment_id,
    blocked: detail.blocked,
    blocking: detail.blocking,
    link_count: detail.link_count,
    link_preview: detail.link_previews[0] ?? null,
    reactions: toReactionCounts(detail.reactions),
    watching: detail.watching,
    updated_at: detail.updated_at,
  };
}

/** Replaces the card with the same id, or adds it. */
export function upsertCard(cards: CardSummary[], card: CardSummary): CardSummary[] {
  return cards.some((existing) => existing.id === card.id) ? cards.map((existing) => (existing.id === card.id ? card : existing)) : [...cards, card];
}
