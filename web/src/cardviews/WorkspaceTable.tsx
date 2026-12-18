import { AvatarStack } from "../components/Avatar";
import { Icon } from "../components/Icon";
import { boardBackgroundStyle } from "../backgrounds";
import { colorValue } from "../board/colors";
import { dueState, formatDate, formatDateTime } from "../board/dates";
import { useSession } from "../session";
import type { ViewCard } from "./viewCard";
import "./workspaceTable.css";

interface Props {
  cards: ViewCard[];
  onOpen: (card: ViewCard) => void;
  /** Marks the card's due date complete or not. */
  onToggleDone: (card: ViewCard, isDone: boolean) => void;
}

/**
 * The cards across boards, in the order the server gave them (the page's sort): a quiet list with
 * the done toggle in front of the title; what a card says besides that (reference, checklist,
 * members, last change) stays in muted small print. Stacked rows on phones.
 */
export function WorkspaceTable({ cards, onOpen, onToggleDone }: Props) {
  const { user } = useSession();
  const areBackgroundsShown = user?.show_board_backgrounds ?? true;

  return (
    <div className="card-table-scroll">
      <table className="workspace-table">
        <thead>
          <tr>
            <th>Card</th>
            <th>List</th>
            <th>Labels</th>
            <th>Due date</th>
            <th>Members</th>
            <th>Board</th>
          </tr>
        </thead>
        <tbody>
          {cards.map((card) => {
            // Done by its list, not by its due date: the card's own toggle cannot undo that.
            const isDoneByList = card.isDone && !card.dueComplete;
            const isToggleable = card.canEdit && !isDoneByList;
            return (
              <tr key={card.id} className={`workspace-row ${card.isDone ? "workspace-row-done" : ""}`} onClick={() => onOpen(card)}>
                <td className="workspace-card">
                  <div className="workspace-card-cell">
                    <button
                      className={`done-toggle ${card.isDone ? "done" : ""}`}
                      role="checkbox"
                      aria-checked={card.isDone}
                      aria-label={`Done: ${card.title}`}
                      disabled={!isToggleable}
                      title={isDoneByList ? "Done because of its list" : card.canEdit ? (card.isDone ? "Mark as not done" : "Mark as done") : "You cannot change this card"}
                      onClick={(event) => {
                        event.stopPropagation();
                        onToggleDone(card, !card.isDone);
                      }}
                    >
                      {card.isDone && <Icon name="check" size={12} />}
                    </button>
                    <div className="workspace-card-text">
                      <button
                        className="card-table-open workspace-title"
                        onClick={(event) => {
                          event.stopPropagation();
                          onOpen(card);
                        }}
                      >
                        {card.title}
                      </button>
                      <div className="workspace-card-meta">
                        <span className="card-ref">{card.ref}</span>
                        {card.checklistTotal > 0 && (
                          <span title={`${card.checklistDone} of ${card.checklistTotal} items done`}>
                            <Icon name="checklist" size={12} /> {card.checklistDone}/{card.checklistTotal}
                          </span>
                        )}
                        {card.updatedAt && <span title={formatDateTime(card.updatedAt)}>Changed {formatDate(card.updatedAt)}</span>}
                      </div>
                      {/* Phones show this one line instead of the other columns, which are hidden there. */}
                      <div className="workspace-phone-meta">
                        <span>{card.ref}</span>
                        {card.labels.length > 0 && (
                          <span className="workspace-phone-dots">
                            {card.labels.map((label, index) => (
                              <span
                                key={`${label.name}-${index}`}
                                className="workspace-phone-dot"
                                style={{ background: colorValue(label.color) }}
                                title={label.name}
                                aria-label={label.name}
                              />
                            ))}
                          </span>
                        )}
                        <span>{card.listTitle}</span>
                        {card.dueAt && <span className={`workspace-due-date due-${dueState(card.dueAt, card.isDone)}`}>{formatDate(card.dueAt)}</span>}
                        {card.checklistTotal > 0 && (
                          <span>
                            <Icon name="checklist" size={11} /> {card.checklistDone}/{card.checklistTotal}
                          </span>
                        )}
                        <span className="workspace-phone-board">{card.boardTitle}</span>
                        {card.members.length > 0 && <AvatarStack people={card.members} size="sm" max={2} />}
                      </div>
                    </div>
                  </div>
                </td>
                <td className="workspace-list">{card.listTitle}</td>
                <td className="workspace-labels">
                  <div className="label-chips card-table-labels">
                    {card.labels.map((label, index) => (
                      <span key={`${label.name}-${index}`} className="label-chip" style={{ background: colorValue(label.color) }} title={label.name}>
                        {label.name}
                      </span>
                    ))}
                  </div>
                </td>
                <td className="workspace-due">
                  {card.dueAt ? (
                    <span className={`workspace-due-date due-${dueState(card.dueAt, card.isDone)}`} title={formatDateTime(card.dueAt)}>
                      {formatDate(card.dueAt)}
                    </span>
                  ) : (
                    <span className="workspace-none" aria-label="No due date">
                      ·
                    </span>
                  )}
                </td>
                <td className="workspace-members">{card.members.length > 0 && <AvatarStack people={card.members} size="sm" max={3} />}</td>
                <td className="workspace-board">
                  <div className="workspace-board-cell">
                    <span className="workspace-board-thumb" style={boardBackgroundStyle(card.boardBackground ?? "", areBackgroundsShown)} />
                    <span className="workspace-board-text">
                      <span className="workspace-board-title">{card.boardTitle}</span>
                      {card.boardOwner && <span className="workspace-board-owner">{card.boardOwner}</span>}
                    </span>
                  </div>
                </td>
              </tr>
            );
          })}
        </tbody>
      </table>
    </div>
  );
}
