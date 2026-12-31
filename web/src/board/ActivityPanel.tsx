import { useMemo, useState } from "react";
import { SidePanel } from "../components/SidePanel";
import { useOnline } from "../online";
import type { BoardActivityItem } from "../types";
import { ActivityRow } from "./ActivityRow";
import { useBoard } from "./BoardContext";
import { useBoardPanels } from "./BoardPanels";
import { useActivityFeed } from "./card/useActivityFeed";
import { describeChange } from "./card/describeChange";
import { useRefreshOnEvent } from "./useRefreshOnEvent";
import "./archive.css";

/** The board's recorded changes, newest first, as a side panel that follows the live events. */
export function ActivityPanel() {
  const { view } = useBoard();
  const { setActivityOpen } = useBoardPanels();
  const { isOffline } = useOnline();
  const [cardId, setCardId] = useState("");
  const feedPath = `/boards/${view.board.id}/activity${cardId ? `?card=${cardId}` : ""}`;
  const { items, hasOlder, isLoading, isLoadingOlder, error, refresh, loadOlder } = useActivityFeed<BoardActivityItem>(feedPath, isOffline);

  const cards = useMemo(() => [...view.cards].sort((a, b) => a.title.localeCompare(b.title)), [view.cards]);

  useRefreshOnEvent(refresh);

  return (
    <SidePanel title="Activity" onClose={() => setActivityOpen(false)}>
      <label className="activity-card-filter">
        Card
        <select value={cardId} onChange={(event) => setCardId(event.target.value)}>
          <option value="">All cards</option>
          {cards.map((card) => (
            <option key={card.id} value={card.id}>
              {card.title}
            </option>
          ))}
        </select>
      </label>
      {isOffline && <p className="hint">The activity is not available offline.</p>}
      {error && <p className="error">{error.message}</p>}
      {isLoading && !isOffline && <p className="hint">Loading…</p>}
      {!isLoading && !error && !isOffline && items.length === 0 && <p className="hint">No activity yet.</p>}
      <ul className="archive-items">
        {items.map((item) => (
          <ActivityRow key={item.id} item={item} text={describeChange(item, view, "a card")} />
        ))}
      </ul>
      {hasOlder && (
        <button className="button wide" disabled={isLoadingOlder} onClick={() => void loadOlder()}>
          Show older
        </button>
      )}
    </SidePanel>
  );
}
