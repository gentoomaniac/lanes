import { useLocation, useNavigate } from "react-router";
import { useOnline } from "../../online";
import type { BoardLogItem } from "../../types";
import { ActivityRow } from "../ActivityRow";
import { useBoard } from "../BoardContext";
import { useActivityFeed } from "../card/useActivityFeed";
import { describeLogEntry, groupsOfSearch, LOG_GROUPS, searchOfGroups, toggledGroups } from "../logEntries";
import { useRefreshOnEvent } from "../useRefreshOnEvent";
import "../archive.css";

/** The board log: when lists, people, cards that come and go, settings, labels and automation changed. */
export function LogSection() {
  const { view } = useBoard();
  const { isOffline } = useOnline();
  const location = useLocation();
  const navigate = useNavigate();
  const shown = groupsOfSearch(location.search);
  const { items, hasOlder, isLoading, isLoadingOlder, error, refresh, loadOlder } = useActivityFeed<BoardLogItem>(`/boards/${view.board.id}/log${searchOfGroups(shown)}`, isOffline);

  useRefreshOnEvent(refresh);

  return (
    <>
      <p className="hint">
        What changed on this board's structure, newest first. Changes made before the log existed are not in it. It follows the activity switches: members see it when their role may see the changes.
      </p>
      <div className="row" role="group" aria-label="Show">
        {LOG_GROUPS.map(({ type, label }) => (
          <button
            key={type}
            className={`button ${shown.includes(type) ? "primary" : ""}`}
            aria-pressed={shown.includes(type)}
            onClick={() => navigate({ search: searchOfGroups(toggledGroups(shown, type)) }, { replace: true })}
          >
            {label}
          </button>
        ))}
      </div>
      {isOffline && <p className="hint">The log is not available offline.</p>}
      {error && <p className="error">{error.message}</p>}
      {isLoading && !isOffline && <p className="hint">Loading…</p>}
      {!isLoading && !error && !isOffline && items.length === 0 && <p className="hint">Nothing has been logged yet.</p>}
      <ul className="archive-items">
        {items.map((item) => (
          <ActivityRow key={item.id} item={item} text={describeLogEntry(item, view)} />
        ))}
      </ul>
      {hasOlder && (
        <button className="button wide" disabled={isLoadingOlder} onClick={() => void loadOlder()}>
          Show older
        </button>
      )}
    </>
  );
}
