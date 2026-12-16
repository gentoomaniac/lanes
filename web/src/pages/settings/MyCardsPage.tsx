import { useEffect, useState } from "react";
import { Link } from "react-router";
import { api, errorMessage } from "../../api";
import { dueState, formatDate } from "../../board/dates";
import { Icon } from "../../components/Icon";
import type { MyCard } from "../../types";
import { OnlineOnly } from "./OnlineOnly";
import "../../board/archive.css";

function MyCards() {
  const [cards, setCards] = useState<MyCard[] | null>(null);
  const [error, setError] = useState("");
  useEffect(() => {
    api.get<MyCard[]>("/me/cards").then(setCards, (e) => setError(errorMessage(e)));
  }, []);

  if (error) return <p className="form-error">{error}</p>;
  if (!cards) return <p className="hint">Loading…</p>;
  if (cards.length === 0) return <p className="hint">You are not a member of any open card.</p>;
  return (
    <ul className="archive-items">
      {cards.map((card) => (
        <li key={card.id} className="archive-item">
          <div className="archive-item-main">
            <Link className="archive-item-title" to={`/b/${card.board_id}/c/${card.id}`}>
              {card.title}
            </Link>
            <p className="archive-item-meta">
              <Link to={`/b/${card.board_id}`}>{card.board_title}</Link> · {card.list_title}
              {card.due_at && (
                <span className={`badge due-${dueState(card.due_at, card.due_complete)}`} title="Due date">
                  <Icon name="clock" /> {formatDate(card.due_at)}
                </span>
              )}
            </p>
          </div>
        </li>
      ))}
    </ul>
  );
}

/** The open cards the user is a member of, across boards, those due first. */
export function MyCardsPage() {
  return (
    <div className="stack">
      <h1>Cards</h1>
      <OnlineOnly what="Your cards">
        <MyCards />
      </OnlineOnly>
    </div>
  );
}
