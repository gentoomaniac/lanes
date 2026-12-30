import { Draggable } from "@hello-pangea/dnd";
import { useRef, useState } from "react";
import { useLocation, useNavigate } from "react-router";
import { AvatarStack } from "../components/Avatar";
import { Icon } from "../components/Icon";
import { ReactionBar } from "../reactions/ReactionBar";
import type { CardSummary, Reaction } from "../types";
import { useBoard, useBoardDisplay } from "./BoardContext";
import { CardContextMenu } from "./CardContextMenu";
import { colorValue } from "./colors";
import { cardPath } from "./paths";
import { dueState, formatDate } from "./dates";
import { LinkPreview, useShowsLinkPreviews } from "./LinkPreview";
import { toReactionCounts } from "./model";

/** Where the menu opens, from the card's corner, when the keyboard asks for it. */
const MENU_KEY_OFFSET_PX = 24;

export function CardFront({ card, index }: { card: CardSummary; index: number }) {
  const { kind, view, setView, canEdit, markBoardRequest, showError } = useBoard();
  const { isFiltering } = useBoardDisplay();
  const showsLinkPreviews = useShowsLinkPreviews();
  const linkPreview = showsLinkPreviews ? card.link_preview : null;
  const navigate = useNavigate();
  const { search } = useLocation();
  // The URL query holds the filter, which has to survive opening a card.
  const openCard = () => navigate({ pathname: cardPath(view.board, card, view.my_role), search });
  const labels = view.labels.filter((label) => card.label_ids.includes(label.id));
  const members = view.members.filter((member) => card.member_ids.includes(member.user_id));
  // The board knows how many people reacted, not who; the bar shows what it has.
  const reactions: Reaction[] = (card.reactions ?? []).map((reaction) => ({ ...reaction, users: [] }));
  const setReactions = (changed: Reaction[]) =>
    setView((current) => ({
      ...current,
      cards: current.cards.map((existing) => (existing.id === card.id ? { ...existing, reactions: toReactionCounts(changed) } : existing)),
    }));
  // Without reactions the "+" is the last item of the meta row (a row of its own when there is
  // none), so that it does not make every card taller on a touch screen.
  const isInFooter = reactions.length === 0;
  // What happens in the bar must neither open the card nor start a drag.
  const reactionBar = (reactions.length > 0 || canEdit) && (
    <div
      className="card-front-reactions"
      onClick={(event) => event.stopPropagation()}
      onKeyDown={(event) => event.stopPropagation()}
      onPointerDown={(event) => event.stopPropagation()}
    >
      <ReactionBar path={`/cards/${card.id}`} reactions={reactions} canReact={canEdit} onChange={setReactions} markRequest={markBoardRequest} onError={showError} isOnCardFront />
    </div>
  );
  // Touch has no right click, and a long press starts the drag.
  const canOpenMenu = kind === "board" && canEdit && !card.archived;
  const [menuPoint, setMenuPoint] = useState<{ x: number; y: number } | null>(null);
  const frontRef = useRef<HTMLDivElement | null>(null);
  const closeMenu = () => {
    setMenuPoint(null);
    frontRef.current?.focus({ preventScroll: true });
  };
  const isChecklistDone = card.checklist_total > 0 && card.checklist_done === card.checklist_total;

  return (
    <>
      <Draggable draggableId={card.id} index={index} isDragDisabled={!canEdit || isFiltering}>
        {(provided, snapshot) => (
          <div
            ref={(element) => {
              provided.innerRef(element);
              frontRef.current = element;
            }}
            {...provided.draggableProps}
            {...provided.dragHandleProps}
            className={`card-front ${snapshot.isDragging ? "dragging" : ""}`}
            role="button"
            tabIndex={0}
            title={canEdit && isFiltering ? "Clear the filter to move cards" : undefined}
            onClick={openCard}
            onKeyDown={(event) => {
              if (event.key === "Enter") openCard();
              const isMenuKey = event.key === "ContextMenu" || (event.key === "F10" && event.shiftKey);
              if (isMenuKey && canOpenMenu && event.target === event.currentTarget) {
                event.preventDefault();
                const { left, top } = event.currentTarget.getBoundingClientRect();
                setMenuPoint({ x: left + MENU_KEY_OFFSET_PX, y: top + MENU_KEY_OFFSET_PX });
              }
            }}
            onContextMenu={(event) => {
              if (!canOpenMenu) return;
              event.preventDefault();
              setMenuPoint({ x: event.clientX, y: event.clientY });
            }}
          >
            {view.board.show_covers &&
              (card.cover_attachment_id ? (
                <img className="card-cover-image" src={`/api/attachments/${card.cover_attachment_id}`} alt="" loading="lazy" draggable={false} />
              ) : (
                card.cover_color && <div className="card-cover" style={{ background: colorValue(card.cover_color) }} />
              ))}
            {linkPreview && <LinkPreview cardId={card.id} preview={linkPreview} variant="compact" />}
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
              {(card.marker || !linkPreview?.is_title) && (
                <div className="card-title">
                  {card.marker && <span className="card-marker">{card.marker}</span>}
                  {!linkPreview?.is_title && card.title}
                </div>
              )}
              <div className="card-footer">
                {card.number > 0 && (
                  <span className="card-number" title={card.ref}>
                    #{card.number}
                  </span>
                )}
                {card.watching && (
                  <span className="badge" title="You are watching this card">
                    <Icon name="eye" />
                  </span>
                )}
                {card.is_template && (
                  <span className="badge" title="Template: new cards can be made from it">
                    Template
                  </span>
                )}
                {card.blocked && (
                  <span className="badge blocked" title="Blocked by a card that is not done yet">
                    Blocked
                  </span>
                )}
                {card.has_description && (
                  <span className="badge" title="Has a description">
                    <Icon name="description" />
                  </span>
                )}
                {card.comment_count > 0 && (
                  <span className="badge" title={`${card.comment_count} comments`}>
                    <Icon name="comment" /> {card.comment_count}
                  </span>
                )}
                {card.attachment_count > 0 && (
                  <span className="badge" title={`${card.attachment_count} attachments`}>
                    <Icon name="attachment" /> {card.attachment_count}
                  </span>
                )}
                {card.checklist_total > 0 && (
                  <span className={`badge ${isChecklistDone ? "due-done" : ""}`} title={`Checklist: ${card.checklist_done} of ${card.checklist_total} items done`}>
                    <Icon name="checklist" /> {card.checklist_done}/{card.checklist_total}
                  </span>
                )}
                {card.link_count > 0 && (
                  <span className="badge" title={`${card.link_count} linked cards`}>
                    <Icon name="link" /> {card.link_count}
                  </span>
                )}
                {card.due_at && (
                  <span className={`badge due-${dueState(card.due_at, card.due_complete)}`} title="Due date">
                    <Icon name="clock" /> {formatDate(card.due_at)}
                  </span>
                )}
                {members.length > 0 && (
                  <span className="card-members">
                    <AvatarStack people={members} size="sm" max={3} />
                  </span>
                )}
                {isInFooter && reactionBar}
              </div>
              {!isInFooter && reactionBar}
            </div>
          </div>
        )}
      </Draggable>
      {menuPoint && <CardContextMenu card={card} point={menuPoint} onClose={closeMenu} />}
    </>
  );
}
