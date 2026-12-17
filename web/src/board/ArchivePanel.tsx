import { useEffect, useState } from "react";
import { useNavigate } from "react-router";
import { Avatar } from "../components/Avatar";
import { AutomationAvatar } from "../components/AutomationAvatar";
import { SidePanel } from "../components/SidePanel";
import type { ArchiveKind, ArchivedCard, ArchivedList } from "../types";
import { boardSettingsPath } from "../pages/settings/sections";
import { ArchiveActions, cardCountLabel, useArchived, useOpenCard } from "./archive";
import { useBoard } from "./BoardContext";
import { useBoardPanels } from "./BoardPanels";
import { cleanupArchiverLabel } from "./automationAuthors";
import { formatDateTime } from "./dates";
import "./archive.css";

const SEARCH_DEBOUNCE_MS = 250;

const TABS: { id: ArchiveKind; label: string }[] = [
  { id: "cards", label: "Cards" },
  { id: "lists", label: "Lists" },
];

/** The board's archive as a side panel: a title search over its archived cards and lists. */
export function ArchivePanel() {
  const { view } = useBoard();
  const { archiveOrigin, setArchiveOrigin } = useBoardPanels();
  const navigate = useNavigate();
  const [tab, setTab] = useState<ArchiveKind>("cards");
  const [search, setSearch] = useState("");
  const [query, setQuery] = useState("");

  const backToSettings = () => {
    setArchiveOrigin(null);
    navigate(boardSettingsPath(view.board.id, "archive"));
  };

  useEffect(() => {
    const timer = setTimeout(() => setQuery(search.trim()), SEARCH_DEBOUNCE_MS);
    return () => clearTimeout(timer);
  }, [search]);

  return (
    <SidePanel title="Archive" onClose={() => setArchiveOrigin(null)} onBack={archiveOrigin === "settings" ? backToSettings : undefined} tabs={TABS} activeTab={tab} onTabChange={(id) => setTab(id as ArchiveKind)}>
      <input
        className="archive-search"
        type="search"
        aria-label="Search the archive"
        placeholder={tab === "cards" ? "Search archived cards…" : "Search archived lists…"}
        value={search}
        onChange={(event) => setSearch(event.target.value)}
      />
      <ArchiveResults key={tab} kind={tab} query={query} />
    </SidePanel>
  );
}

function ArchiveResults({ kind, query }: { kind: ArchiveKind; query: string }) {
  const { items, hasMore, isLoading, loadMore, remove } = useArchived(kind, query);
  if (isLoading) return <p className="hint">Loading…</p>;
  if (items.length === 0) return <p className="hint">{query ? "Nothing matches." : kind === "cards" ? "No archived cards." : "No archived lists."}</p>;
  return (
    <>
      <ul className="archive-items">
        {items.map((item) => (
          <li key={item.id} className="archive-item">
            {kind === "cards" ? <ArchivedCardItem card={item as ArchivedCard} onGone={remove} /> : <ArchivedListItem list={item as ArchivedList} onGone={remove} />}
          </li>
        ))}
      </ul>
      {hasMore && (
        <button className="button wide" onClick={() => void loadMore()}>
          Show more
        </button>
      )}
    </>
  );
}

function ArchivedCardItem({ card, onGone }: { card: ArchivedCard; onGone: (id: string) => void }) {
  const openCard = useOpenCard();
  const { view } = useBoard();
  const by = card.archived_by;
  const cleanup = cleanupArchiverLabel(card.archived_by_cleanup_list_id, view);
  return (
    <>
      {by && <Avatar name={by.name} color={by.avatar_color} url={by.avatar_url} size="sm" bot={by.bot} />}
      {cleanup && <AutomationAvatar size="sm" title={cleanup} />}
      <div className="archive-item-main">
        <button className="archive-item-title" onClick={() => openCard(card.id)}>
          {card.title}
        </button>
        <p className="archive-item-meta">
          from <strong>{card.list_title}</strong>
          {by && <> · archived by {by.name}</>}
          {cleanup && <> · archived by {cleanup}</>}
          <br />
          {formatDateTime(card.archived_at)}
        </p>
        <ArchiveActions kind="cards" item={card} onGone={onGone} />
      </div>
    </>
  );
}

function ArchivedListItem({ list, onGone }: { list: ArchivedList; onGone: (id: string) => void }) {
  return (
    <div className="archive-item-main">
      <span className="archive-item-title static">{list.title}</span>
      <p className="archive-item-meta">{cardCountLabel(list.card_count)}</p>
      <ArchiveActions kind="lists" item={list} onGone={onGone} />
    </div>
  );
}
