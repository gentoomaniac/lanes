import { AvatarStack } from "../../components/Avatar";
import type { CardDetail } from "../../types";
import { useBoard } from "../BoardContext";
import { colorValue } from "../colors";
import { dueState, formatDateTime } from "../dates";

const DUE_LABELS = { done: "Complete", overdue: "Overdue", soon: "Due soon", later: "" };

function DueBadge({ dueAt, isComplete }: { dueAt: string; isComplete: boolean }) {
  const state = dueState(dueAt, isComplete);
  return state === "later" ? null : <span className={`badge due-${state}`}>{DUE_LABELS[state]}</span>;
}

interface CardMetaProps {
  card: CardDetail;
  patchCard: (patch: Record<string, unknown>) => Promise<void>;
}

/** The members, labels and dates of the card, read at a glance above its description. */
export function CardMeta({ card, patchCard }: CardMetaProps) {
  const { view, canEdit } = useBoard();
  const labels = view.labels.filter((label) => card.labels.some((cardLabel) => cardLabel.id === label.id));

  if (card.members.length === 0 && labels.length === 0 && !card.due_at && !card.start_at) return null;
  return (
    <div className="card-meta">
      {card.members.length > 0 && (
        <div>
          <h4>Members</h4>
          <AvatarStack people={card.members} max={8} />
        </div>
      )}
      {labels.length > 0 && (
        <div>
          <h4>Labels</h4>
          <div className="label-chips big">
            {labels.map((label) => (
              <span key={label.id} className="label-chip" style={{ background: colorValue(label.color) }}>
                {label.name}
              </span>
            ))}
          </div>
        </div>
      )}
      {(card.due_at || card.start_at) && (
        <div>
          <h4>Dates</h4>
          <div className="row">
            {card.due_at && (
              <input type="checkbox" aria-label="Due date complete" checked={card.due_complete} disabled={!canEdit} onChange={(e) => void patchCard({ due_complete: e.target.checked })} />
            )}
            <span>
              {card.start_at && formatDateTime(card.start_at)}
              {card.start_at && card.due_at && " – "}
              {card.due_at && formatDateTime(card.due_at)}
            </span>
            {card.due_at && <DueBadge dueAt={card.due_at} isComplete={card.due_complete} />}
          </div>
        </div>
      )}
    </div>
  );
}
