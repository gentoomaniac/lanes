import { Draggable } from "@hello-pangea/dnd";
import { useNavigate } from "react-router";
import { AvatarStack } from "../components/Avatar";
import { Icon } from "../components/Icon";
import type { CardSummary } from "../types";
import { useBoard } from "./BoardContext";
import { colorValue } from "./colors";
import { dueState, formatDate } from "./dates";

export function CardFront({ card, index }: { card: CardSummary; index: number }) {
  const { view, canEdit } = useBoard();
  const navigate = useNavigate();
  const labels = view.labels.filter((label) => card.label_ids.includes(label.id));
  const members = view.members.filter((member) => card.member_ids.includes(member.user_id));

  return (
    <Draggable draggableId={card.id} index={index} isDragDisabled={!canEdit}>
      {(provided, snapshot) => (
        <div
          ref={provided.innerRef}
          {...provided.draggableProps}
          {...provided.dragHandleProps}
          className={`card-front ${snapshot.isDragging ? "dragging" : ""}`}
          role="button"
          tabIndex={0}
          onClick={() => navigate(`/b/${view.board.id}/c/${card.id}`)}
          onKeyDown={(event) => event.key === "Enter" && navigate(`/b/${view.board.id}/c/${card.id}`)}
        >
          {card.cover_color && <div className="card-cover" style={{ background: colorValue(card.cover_color) }} />}
          <div className="card-front-body">
            {labels.length > 0 && (
              <div className="label-chips">
                {labels.map((label) => (
                  <span key={label.id} className="label-chip" style={{ background: colorValue(label.color) }} title={label.name}>
                    {label.name}
                  </span>
                ))}
              </div>
            )}
            <div className="card-title">{card.title}</div>
            <div className="card-footer">
              {card.due_at && (
                <span className={`badge due-${dueState(card.due_at, card.due_complete)}`} title="Due date">
                  <Icon name="clock" /> {formatDate(card.due_at)}
                </span>
              )}
              {card.has_description && (
                <span className="badge" title="Has a description">
                  <Icon name="description" />
                </span>
              )}
              {card.checklist_total > 0 && (
                <span className={`badge ${card.checklist_done === card.checklist_total ? "due-done" : ""}`} title="Checklist items done">
                  <Icon name="checklist" /> {card.checklist_done}/{card.checklist_total}
                </span>
              )}
              {card.comment_count > 0 && (
                <span className="badge" title="Comments">
                  <Icon name="comment" /> {card.comment_count}
                </span>
              )}
              {members.length > 0 && (
                <span className="card-members">
                  <AvatarStack people={members} size="sm" max={3} />
                </span>
              )}
            </div>
          </div>
        </div>
      )}
    </Draggable>
  );
}
