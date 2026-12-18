import type { Person } from "../types";

/** What the table and calendar show of a card, whether it came from one board or from the workspace. */
export interface ViewCard {
  id: string;
  boardId: string;
  boardTitle: string;
  /** Only cards of the workspace page know the look and owner of their board. */
  boardBackground?: string;
  boardOwner?: string;
  listTitle: string;
  title: string;
  /** The card's number on its board, and its reference with the board's slug. */
  number: number;
  ref: string;
  dueAt: string | null;
  dueComplete: boolean;
  /** Due date completed or in a done list. */
  isDone: boolean;
  labels: { name: string; color: string }[];
  members: Person[];
  checklistTotal: number;
  checklistDone: number;
  /** Null in a board saved for offline reading before cards had it. */
  updatedAt: string | null;
  /** The viewer may change the card (drag it to another day). */
  canEdit: boolean;
}

/** A card of `GET /api/me/cards`. */
export interface WorkspaceCard {
  id: string;
  title: string;
  number: number;
  ref: string;
  board_id: string;
  board_title: string;
  board_background: string;
  board_owner: string;
  list_id: string;
  list_title: string;
  due_at: string | null;
  due_complete: boolean;
  is_done: boolean;
  updated_at: string;
  checklist_total: number;
  checklist_done: number;
  labels: { name: string; color: string }[];
  members: Person[];
  can_edit: boolean;
}

/** A label name of `GET /api/me/labels`, with the color of one of the labels of that name. */
export interface WorkspaceLabel {
  name: string;
  color: string;
}

export interface WorkspaceCardPage {
  cards: WorkspaceCard[];
  truncated: boolean;
}

export function fromWorkspaceCard(card: WorkspaceCard): ViewCard {
  return {
    id: card.id,
    boardId: card.board_id,
    boardTitle: card.board_title,
    boardBackground: card.board_background,
    boardOwner: card.board_owner,
    listTitle: card.list_title,
    title: card.title,
    number: card.number,
    ref: card.ref,
    dueAt: card.due_at,
    dueComplete: card.due_complete,
    isDone: card.is_done,
    labels: card.labels,
    members: card.members,
    checklistTotal: card.checklist_total,
    checklistDone: card.checklist_done,
    updatedAt: card.updated_at,
    canEdit: card.can_edit,
  };
}
