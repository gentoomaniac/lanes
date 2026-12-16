import { useEffect, useState } from "react";
import { Link } from "react-router";
import { api, errorMessage } from "../../api";
import { olderFeed } from "../../board/card/activityFeed";
import { describeChange } from "../../board/card/describeChange";
import { formatDateTime } from "../../board/dates";
import { useSession } from "../../session";
import type { MyActivityItem, MyActivityPage } from "../../types";
import { OnlineOnly } from "./OnlineOnly";
import "../../board/archive.css";

function MyActivity() {
  const { user } = useSession();
  const [items, setItems] = useState<MyActivityItem[] | null>(null);
  const [hasOlder, setHasOlder] = useState(false);
  const [isLoadingOlder, setIsLoadingOlder] = useState(false);
  const [error, setError] = useState("");

  useEffect(() => {
    api.get<MyActivityPage>("/me/activity").then(
      (page) => {
        setItems(page.items);
        setHasOlder(page.has_more);
      },
      (e) => setError(errorMessage(e)),
    );
  }, []);

  const loadOlder = async () => {
    const oldest = items?.[items.length - 1];
    if (!oldest) return;
    setIsLoadingOlder(true);
    try {
      // The time lets the server continue even when the oldest item is gone meanwhile.
      const page = await api.get<MyActivityPage>(`/me/activity?before=${oldest.id}&before_at=${encodeURIComponent(oldest.created_at)}`);
      setHasOlder(page.has_more);
      setItems((current) => olderFeed(current ?? [], page));
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setIsLoadingOlder(false);
    }
  };

  if (error) return <p className="form-error">{error}</p>;
  if (!items) return <p className="hint">Loading…</p>;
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
