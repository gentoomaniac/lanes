import { useMemo, useState } from "react";
import { Avatar, botLabel } from "../components/Avatar";
import { AutomationAvatar } from "../components/AutomationAvatar";
import { SidePanel } from "../components/SidePanel";
import { useOnline } from "../online";
import type { BoardActivityItem } from "../types";
import { useOpenCard } from "./archive";
import { useBoard } from "./BoardContext";
import { useBoardPanels } from "./BoardPanels";
import { useActivityFeed } from "./card/useActivityFeed";
import { automationActorLabel, automationAuthorsMeta, describeChange } from "./card/describeChange";
import { formatDateTime } from "./dates";
import { useRefreshOnEvent } from "./useRefreshOnEvent";
import "./archive.css";

/** The board's recorded changes, newest first, as a side panel that follows the live events. */
export function ActivityPanel() {
  const { view } = useBoard();
  const { setActivityOpen } = useBoardPanels();
  const { isOffline } = useOnline();
  const openCard = useOpenCard();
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
        {items.map((item) => {
          const automation = automationActorLabel(item, view);
          const author = automation ?? item.user_name ?? "Someone";
          return (
            <li key={item.id} className="archive-item">
              {automation ? <AutomationAvatar size="sm" title={automation} /> : <Avatar name={author} color={item.avatar_color ?? ""} url={item.avatar_url} size="sm" bot={item.bot} />}
              <div className="archive-item-main">
                <strong>{botLabel(author, item.bot)}</strong> {describeChange(item, view, "a card")}
                {item.card_id && item.card_title && (
                  <button className="archive-item-title" onClick={() => openCard(item.card_id!)}>
                    {item.card_title}
                  </button>
                )}
                <p className="archive-item-meta">{[formatDateTime(item.created_at), automationAuthorsMeta(item)].filter(Boolean).join(" · ")}</p>
              </div>
            </li>
          );
        })}
      </ul>
      {hasOlder && (
        <button className="button wide" disabled={isLoadingOlder} onClick={() => void loadOlder()}>
          Show older
        </button>
      )}
    </SidePanel>
  );
}
