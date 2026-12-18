import { Icon } from "../components/Icon";
import type { ViewCard } from "./viewCard";

/** The round toggle in front of a card's title: outlined while open, filled with a check once done. */
export function DoneToggle({ card, onToggle }: { card: ViewCard; onToggle: (isDone: boolean) => void }) {
  // Done by its list, not by its due date: the card's own toggle cannot undo that.
  const isDoneByList = card.isDone && !card.dueComplete;
  return (
    <button
      className={`done-toggle ${card.isDone ? "done" : ""}`}
      role="checkbox"
      aria-checked={card.isDone}
      aria-label={`Done: ${card.title}`}
      disabled={!card.canEdit || isDoneByList}
      title={isDoneByList ? "Done because of its list" : card.canEdit ? (card.isDone ? "Mark as not done" : "Mark as done") : "You cannot change this card"}
      onClick={(event) => {
        event.stopPropagation();
        onToggle(!card.isDone);
      }}
    >
      {card.isDone && <Icon name="check" size={12} />}
    </button>
  );
}
