import { useMemo, useState } from "react";
import { AvatarStack } from "../components/Avatar";
import { Icon } from "../components/Icon";
import { colorValue } from "../board/colors";
import { dueState, formatDate, formatDateTime } from "../board/dates";
import { sortCards, type SortDirection, type SortKey } from "./tableSort";
import type { ViewCard } from "./viewCard";
import "./cardviews.css";

interface Column {
  key: SortKey;
  label: string;
}

const COLUMNS: Column[] = [
  { key: "number", label: "#" },
  { key: "title", label: "Card" },
  { key: "board", label: "Board" },
  { key: "list", label: "List" },
  { key: "labels", label: "Labels" },
  { key: "members", label: "Members" },
  { key: "due", label: "Due" },
  { key: "checklist", label: "Checklist" },
  { key: "updated", label: "Updated" },
];

/** One row per card with sortable columns. The board column is for views across boards. */
export function CardTable({ cards, showBoard, onOpen }: { cards: ViewCard[]; showBoard: boolean; onOpen: (card: ViewCard) => void }) {
  const [sort, setSort] = useState<{ key: SortKey; direction: SortDirection }>({ key: "due", direction: "asc" });
  const rows = useMemo(() => sortCards(cards, sort.key, sort.direction), [cards, sort]);
  const columns = COLUMNS.filter((column) => showBoard || column.key !== "board");

  const sortBy = (key: SortKey) => setSort((current) => ({ key, direction: current.key === key && current.direction === "asc" ? "desc" : "asc" }));

  if (cards.length === 0) return <p className="cardviews-empty">No cards to show.</p>;
  return (
    <div className="card-table-scroll">
      <table className="card-table">
        <thead>
          <tr>
            {columns.map((column) => (
              <th key={column.key} aria-sort={sort.key === column.key ? (sort.direction === "asc" ? "ascending" : "descending") : "none"}>
                <button className="card-table-sort" onClick={() => sortBy(column.key)}>
                  {column.label}
                  {sort.key === column.key && <span aria-hidden="true">{sort.direction === "asc" ? " ▲" : " ▼"}</span>}
                </button>
              </th>
            ))}
          </tr>
        </thead>
        <tbody>
          {rows.map((card) => (
            <tr key={card.id} className={`card-table-row ${card.isDone ? "card-table-row-done" : ""}`} onClick={() => onOpen(card)}>
              {/* Across boards a bare number says nothing, so the reference is shown. */}
              <td className="card-ref">{showBoard ? card.ref : `#${card.number}`}</td>
              <td className="card-table-title">
                <button
                  className="card-table-open"
                  onClick={(event) => {
                    event.stopPropagation();
                    onOpen(card);
                  }}
                >
                  {card.title}
                </button>
              </td>
              {showBoard && <td>{card.boardTitle}</td>}
              <td>{card.listTitle}</td>
              <td>
                <div className="label-chips card-table-labels">
                  {card.labels.map((label, index) => (
                    <span key={index} className="label-chip" style={{ background: colorValue(label.color) }} title={label.name}>
                      {label.name}
                    </span>
                  ))}
                </div>
              </td>
              <td>{card.members.length > 0 && <AvatarStack people={card.members} size="sm" max={3} />}</td>
              <td>
                {card.dueAt && (
                  <span className={`badge due-${dueState(card.dueAt, card.dueComplete)}`} title={formatDateTime(card.dueAt)}>
                    <Icon name="clock" /> {formatDate(card.dueAt)}
                  </span>
                )}
              </td>
              <td>
                {card.checklistTotal > 0 && (
                  <span className={`badge ${card.checklistDone === card.checklistTotal ? "due-done" : ""}`} title={`${card.checklistDone} of ${card.checklistTotal} items done`}>
                    <Icon name="checklist" /> {card.checklistDone}/{card.checklistTotal}
                  </span>
                )}
              </td>
              <td title={card.updatedAt ? formatDateTime(card.updatedAt) : undefined}>{card.updatedAt && formatDate(card.updatedAt)}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}
