import { useEffect, useMemo, useRef, useState } from "react";
import { dueState, formatDateTime } from "../board/dates";
import { Icon } from "../components/Icon";
import { addDays, dayKey, localeWeekStart, monthDays, moveToDay, rangeOf, startOfDay, weekdayNames, weekDays } from "./calendar";
import { ViewSwitch } from "./ViewSwitch";
import type { ViewCard } from "./viewCard";
import "./cardviews.css";

type Mode = "month" | "week";

interface CardCalendarProps {
  cards: ViewCard[];
  showBoard: boolean;
  onOpen: (card: ViewCard) => void;
  /** Called when an editor drops a card on another day; the due time of day stays. */
  onMoveDue: (card: ViewCard, dueAt: string) => void;
  /** Told the shown date range (ISO times, end exclusive) on first render and whenever it or this callback changes (pass a stable one), for views that load cards by range. */
  onRangeChange?: (range: { from: string; to: string }) => void;
}

/** Cards on the days they are due, as a month or a week; editors drag a card to another day. */
export function CardCalendar({ cards, showBoard, onOpen, onMoveDue, onRangeChange }: CardCalendarProps) {
  const [mode, setMode] = useState<Mode>("month");
  const [anchor, setAnchor] = useState(() => startOfDay(new Date()));
  const draggedCard = useRef<ViewCard | null>(null);
  const [hoveredDay, setHoveredDay] = useState("");
  const weekStart = useMemo(() => localeWeekStart(), []);

  const days = useMemo(() => (mode === "month" ? monthDays(anchor, weekStart) : weekDays(anchor, weekStart)), [mode, anchor, weekStart]);
  const { from, to } = rangeOf(days);
  useEffect(() => onRangeChange?.({ from, to }), [from, to, onRangeChange]);

  const cardsByDay = useMemo(() => {
    const byDay = new Map<string, ViewCard[]>();
    for (const card of cards) {
      if (!card.dueAt) continue;
      const key = dayKey(new Date(card.dueAt));
      byDay.set(key, [...(byDay.get(key) ?? []), card]);
    }
    for (const dayCards of byDay.values()) dayCards.sort((a, b) => new Date(a.dueAt!).getTime() - new Date(b.dueAt!).getTime());
    return byDay;
  }, [cards]);
  const undatedCount = cards.filter((card) => !card.dueAt).length;

  const step = (direction: 1 | -1) =>
    setAnchor((current) => (mode === "month" ? new Date(current.getFullYear(), current.getMonth() + direction, 1) : addDays(current, 7 * direction)));
  const todayKey = dayKey(new Date());
  const title =
    mode === "month"
      ? anchor.toLocaleDateString(undefined, { month: "long", year: "numeric" })
      : `${days[0].toLocaleDateString(undefined, { month: "short", day: "numeric" })} – ${days[6].toLocaleDateString(undefined, { dateStyle: "medium" })}`;

  const drop = (day: Date) => {
    const card = draggedCard.current;
    draggedCard.current = null;
    setHoveredDay("");
    if (!card?.dueAt || dayKey(new Date(card.dueAt)) === dayKey(day)) return;
    onMoveDue(card, moveToDay(card.dueAt, day));
  };

  return (
    <div className="calendar">
      <div className="calendar-bar">
        <button className="board-button" onClick={() => step(-1)} aria-label={mode === "month" ? "Previous month" : "Previous week"}>
          <Icon name="back" />
        </button>
        <button className="board-button" onClick={() => setAnchor(startOfDay(new Date()))}>
          Today
        </button>
        <button className="board-button" onClick={() => step(1)} aria-label={mode === "month" ? "Next month" : "Next week"}>
          <span className="calendar-forward">
            <Icon name="back" />
          </span>
        </button>
        <h2 className="calendar-title" aria-live="polite">
          {title}
        </h2>
        <span className="spacer" />
        {undatedCount > 0 && <span className="calendar-undated">{undatedCount === 1 ? "1 card has no due date and isn't shown" : `${undatedCount} cards have no due date and aren't shown`}</span>}
        <ViewSwitch
          label="Calendar range"
          options={[
            { value: "month", label: "Month" },
            { value: "week", label: "Week" },
          ]}
          value={mode}
          onChange={setMode}
        />
      </div>
      <div className="calendar-scroll">
        <div className={`calendar-grid ${mode}`}>
          {weekdayNames(weekStart).map((name) => (
            <div key={name} className="calendar-weekday">
              {name}
            </div>
          ))}
          {days.map((day) => {
            const key = dayKey(day);
            const isOtherMonth = mode === "month" && day.getMonth() !== anchor.getMonth();
            return (
              <div
                key={key}
                className={`calendar-day ${key === todayKey ? "today" : ""} ${isOtherMonth ? "other-month" : ""} ${hoveredDay === key ? "drop-target" : ""}`}
                data-day={key}
                role="group"
                aria-label={day.toLocaleDateString(undefined, { dateStyle: "full" })}
                onDragOver={(event) => {
                  if (!draggedCard.current) return;
                  event.preventDefault();
                  setHoveredDay(key);
                }}
                onDragLeave={() => setHoveredDay((current) => (current === key ? "" : current))}
                onDrop={(event) => {
                  event.preventDefault();
                  drop(day);
                }}
              >
                <div className="calendar-day-number" aria-current={key === todayKey ? "date" : undefined}>
                  {day.getDate()}
                </div>
                {(cardsByDay.get(key) ?? []).map((card) => (
                  <button
                    key={card.id}
                    className={`calendar-card due-${dueState(card.dueAt!, card.dueComplete)}`}
                    draggable={card.canEdit}
                    title={`${card.title}\n${showBoard ? `${card.boardTitle} · ` : ""}${card.listTitle}\n${formatDateTime(card.dueAt!)}`}
                    onClick={() => onOpen(card)}
                    onDragStart={(event) => {
                      draggedCard.current = card;
                      event.dataTransfer.effectAllowed = "move";
                      event.dataTransfer.setData("text/plain", card.id);
                    }}
                    onDragEnd={() => {
                      draggedCard.current = null;
                      setHoveredDay("");
                    }}
                  >
                    {card.title}
                  </button>
                ))}
              </div>
            );
          })}
        </div>
      </div>
    </div>
  );
}
