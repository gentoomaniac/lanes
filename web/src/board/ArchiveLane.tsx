import { Icon } from "../components/Icon";
import { ArchiveActions, cardCountLabel, useArchived, useOpenCard } from "./archive";
import { useBoardPanels } from "./BoardPanels";
import { formatDate } from "./dates";
import "./archive.css";

/**
 * The board's last lane: archived lists as group headers with their card counts, then archived
 * cards, newest archived first. Read-only: nothing is dragged into or out of it, and no card is
 * added; a card opens read-only in the card dialog.
 */
export function ArchiveLane() {
  const { setArchiveOrigin } = useBoardPanels();
  const openCard = useOpenCard();
  const cards = useArchived("cards", "");
  const lists = useArchived("lists", "");
  const isEmpty = cards.items.length === 0 && lists.items.length === 0;

  return (
    <div className="list-slot archive-lane">
      <section className="list archive" aria-label="Archive">
        <header className="list-header">
          <h3 className="list-title">
            <Icon name="archive" size={16} /> Archive
          </h3>
          <button className="icon-button" onClick={() => setArchiveOrigin("lane")} aria-label="Open the archive panel" title="Search the archive">
            <Icon name="search" size={16} />
          </button>
        </header>
        <div className="list-cards">
          {isEmpty && !cards.isLoading && !lists.isLoading && <p className="hint">Nothing is archived.</p>}
          {lists.items.map((list) => (
            <div key={list.id} className="archive-lane-item archive-lane-list">
              <div className="card-title">
                <span className="role-badge">List</span> {list.title}
              </div>
              <p className="archive-item-meta">{cardCountLabel(list.card_count)}</p>
              <ArchiveActions kind="lists" item={list} onGone={lists.remove} />
            </div>
          ))}
          {cards.items.map((card) => (
            <div key={card.id} className="archive-lane-item">
              <button className="archive-item-title" onClick={() => openCard(card.id)}>
                {card.title}
              </button>
              <p className="archive-item-meta">
                from <strong>{card.list_title}</strong> · {formatDate(card.archived_at)}
              </p>
              <ArchiveActions kind="cards" item={card} onGone={cards.remove} />
            </div>
          ))}
          {lists.hasMore && (
            <button className="button" onClick={() => void lists.loadMore()}>
              Show more lists
            </button>
          )}
          {cards.hasMore && (
            <button className="button" onClick={() => void cards.loadMore()}>
              Show more
            </button>
          )}
        </div>
      </section>
    </div>
  );
}
