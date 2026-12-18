import { AvatarStack } from "../components/Avatar";
import { Icon } from "../components/Icon";
import { colorValue } from "../board/colors";
import { dueState, formatDate, formatDateTime } from "../board/dates";
import { DoneToggle } from "./DoneToggle";
import type { ViewCard } from "./viewCard";
import "./workspaceTable.css";

/** The sort values of `GET /api/me/cards` that a column header stands for. */
export type CompactSortKey = "title" | "board" | "due" | "updated";

interface Props {
  cards: ViewCard[];
  sort: string;
  onSort: (key: CompactSortKey) => void;
  onOpen: (card: ViewCard) => void;
  onToggleDone: (card: ViewCard, isDone: boolean) => void;
}

/**
 * The compact layout of the cards table: one dense line per card with every column (reference
 * inline in front of the title). The headers that the server can sort by choose the page's sort.
 * Phones show the toggle, the title and the due date only.
 */
export function CompactTable({ cards, sort, onSort, onOpen, onToggleDone }: Props) {
  const header = (label: string, key?: CompactSortKey) => (
    <th aria-sort={key && sort === key ? "ascending" : undefined}>
      {key ? (
        <button className="compact-sort" onClick={() => onSort(key)}>
          {label}
          {sort === key && <span aria-hidden="true"> ▾</span>}
        </button>
      ) : (
        label
      )}
    </th>
  );

  return (
    <div className="card-table-scroll">
      <table className="compact-table">
        <thead>
          <tr>
            {header("Card", "title")}
            {header("Board", "board")}
            {header("List")}
            {header("Labels")}
            {header("Members")}
            {header("Due", "due")}
            {header("Checklist")}
            {header("Updated", "updated")}
          </tr>
        </thead>
        <tbody>
          {cards.map((card) => (
            <tr key={card.id} className={`workspace-row ${card.isDone ? "workspace-row-done" : ""}`} onClick={() => onOpen(card)}>
              <td className="compact-card">
                <div className="compact-card-cell">
                  <DoneToggle card={card} onToggle={(isDone) => onToggleDone(card, isDone)} />
                  <span className="compact-ref">{card.ref}</span>
                  <button
                    className="card-table-open compact-title"
                    onClick={(event) => {
                      event.stopPropagation();
                      onOpen(card);
                    }}
                  >
                    {card.title}
                  </button>
                </div>
              </td>
              <td className="compact-muted compact-extra">{card.boardTitle}</td>
              <td className="compact-muted compact-extra">{card.listTitle}</td>
              <td className="compact-extra">
                <div className="label-chips card-table-labels">
                  {card.labels.map((label, index) => (
                    <span key={`${label.name}-${index}`} className="label-chip" style={{ background: colorValue(label.color) }} title={label.name}>
                      {label.name}
                    </span>
                  ))}
                </div>
              </td>
              <td className="compact-extra">{card.members.length > 0 && <AvatarStack people={card.members} size="sm" max={3} />}</td>
              <td className="compact-due">
                {card.dueAt && (
                  <span className={`workspace-due-date due-${dueState(card.dueAt, card.isDone)}`} title={formatDateTime(card.dueAt)}>
                    {formatDate(card.dueAt)}
                  </span>
                )}
              </td>
              <td className="compact-muted compact-extra">
                {card.checklistTotal > 0 && (
                  <span title={`${card.checklistDone} of ${card.checklistTotal} items done`}>
                    <Icon name="checklist" size={12} /> {card.checklistDone}/{card.checklistTotal}
                  </span>
                )}
              </td>
              <td className="compact-muted compact-extra" title={card.updatedAt ? formatDateTime(card.updatedAt) : undefined}>
                {card.updatedAt && formatDate(card.updatedAt)}
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}
