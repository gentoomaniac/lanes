import { Link } from "react-router";
import { useActivityFeed } from "../../board/card/useActivityFeed";
import { describeChange } from "../../board/card/describeChange";
import { formatDateTime } from "../../board/dates";
import { useSession } from "../../session";
import type { MyActivityItem } from "../../types";
import { OnlineOnly } from "./OnlineOnly";
import "../../board/archive.css";

function MyActivity() {
  const { user } = useSession();
  const { items, hasOlder, isLoading, isLoadingOlder, error, loadOlder } = useActivityFeed<MyActivityItem>("/me/activity");

  if (error) return <p className="form-error">{error.message}</p>;
  if (isLoading) return <p className="hint">Loading…</p>;
  if (items.length === 0) return <p className="hint">Nothing yet. The changes you make on boards show up here.</p>;
  return (
    <>
      <ul className="archive-items">
        {items.map((item) => (
          <li key={item.id} className="archive-item">
            <div className="archive-item-main">
              You {describeChange({ ...item, user_id: user?.id ?? null }, null, "a card")}
              {item.card_id && item.card_title && (
                <Link className="archive-item-title" to={`/b/${item.board_id}/c/${item.card_id}`}>
                  {item.card_title}
                </Link>
              )}
              <p className="archive-item-meta">
                <Link to={`/b/${item.board_id}`}>{item.board_title}</Link> · {formatDateTime(item.created_at)}
              </p>
            </div>
          </li>
        ))}
      </ul>
      {hasOlder && (
        <button className="button" disabled={isLoadingOlder} onClick={() => void loadOlder()}>
          Show older
        </button>
      )}
    </>
  );
}

/** The changes the user made on boards they can still read, newest first. */
export function ActivityPage() {
  return (
    <div className="stack">
      <h1>Activity</h1>
      <OnlineOnly what="Your activity">
        <MyActivity />
      </OnlineOnly>
    </div>
  );
}
