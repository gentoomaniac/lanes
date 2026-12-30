import { useMemo } from "react";
import { useLocation, useNavigate } from "react-router";
import { api, errorMessage } from "../api";
import { CardCalendar } from "../cardviews/CardCalendar";
import { CardTable } from "../cardviews/CardTable";
import type { BoardView, CardSummary } from "../types";
import type { ViewCard } from "../cardviews/viewCard";
import { useBoard, useBoardDisplay } from "./BoardContext";
import { cardPath } from "./paths";

function toViewCard(card: CardSummary, view: BoardView, canEdit: boolean): ViewCard {
  const list = view.lists.find((candidate) => candidate.id === card.list_id);
  return {
    id: card.id,
    boardId: view.board.id,
    boardTitle: view.board.title,
    listTitle: list?.title ?? "",
    title: card.title,
    number: card.number,
    ref: card.ref,
    dueAt: card.due_at,
    dueComplete: card.due_complete,
    isDone: card.due_complete || (list?.is_done ?? false),
    labels: view.labels.filter((label) => card.label_ids.includes(label.id)),
    members: view.members.filter((member) => card.member_ids.includes(member.user_id)),
    checklistTotal: card.checklist_total,
    checklistDone: card.checklist_done,
    // Missing in a copy saved for offline reading before cards had it.
    updatedAt: card.updated_at ?? null,
    canEdit,
  };
}

/** The board's cards as a table or a calendar instead of lanes; the board filter applies. */
export function BoardCardViews({ kind }: { kind: "table" | "calendar" }) {
  const { view, canEdit, setView, reload, showError } = useBoard();
  const { isCardShown } = useBoardDisplay();
  const navigate = useNavigate();
  const { search } = useLocation();
  const cards = useMemo(() => view.cards.filter(isCardShown).map((card) => toViewCard(card, view, canEdit)), [view, isCardShown, canEdit]);

  // The URL query holds the filter and the view, which have to survive opening a card.
  const openCard = (card: ViewCard) => navigate({ pathname: cardPath(view.board, card, view.my_role), search });

  const moveDue = async (card: ViewCard, dueAt: string) => {
    setView((current) => ({ ...current, cards: current.cards.map((existing) => (existing.id === card.id ? { ...existing, due_at: dueAt } : existing)) }));
    try {
      await api.patch(`/cards/${card.id}`, { due_at: dueAt });
    } catch (e) {
      showError(errorMessage(e));
      await reload();
    }
  };

  return (
    <div className="cardviews-panel">
      {kind === "table" ? <CardTable cards={cards} showBoard={false} onOpen={openCard} /> : <CardCalendar cards={cards} showBoard={false} onOpen={openCard} onMoveDue={(card, dueAt) => void moveDue(card, dueAt)} />}
    </div>
  );
}
