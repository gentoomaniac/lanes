import { useCallback, useEffect, useMemo, useRef, useState, type FormEvent } from "react";
import { Link, Outlet, useMatch, useNavigate } from "react-router";
import { api, errorMessage } from "../api";
import { BoardContext, type BoardContextValue } from "../board/BoardContext";
import { dueState, formatDate } from "../board/dates";
import { useBoardEvents, type BoardEvent } from "../board/liveUpdates";
import { toSummary } from "../board/model";
import { memberCardPath } from "../board/paths";
import { useConfirm } from "../components/Confirm";
import { FormError } from "../components/FormError";
import { Icon } from "../components/Icon";
import { newestRequestGuard } from "../newestRequest";
import { useOnline } from "../online";
import { useSession } from "../session";
import type { Board, BoardView, CardDetail, InboxCard, InboxView } from "../types";
import { useAction } from "../useAction";
import { firstLine, inboxCardText } from "./inboxCard";
import { MoveToBoardDialog } from "./MoveToBoardDialog";
import "./inbox.css";

/** Several events often arrive together; one refetch covers them. */
const REFETCH_DEBOUNCE_MS = 150;
const ERROR_TOAST_MS = 6000;
const EXCERPT_CHARS = 200;

const NO_INBOX: InboxView = { board_id: null, list_id: null, cards: [], archived_count: 0 };

/**
 * What the card dialog sees of the inbox: a board of one list, no labels and no members, where
 * the user can edit. The dialog reads `kind` to leave out what has no meaning here.
 */
function inboxAsBoardView(inbox: InboxView): BoardView {
  const board: Board = {
    id: inbox.board_id ?? "",
    title: "Inbox",
    slug: "",
    owner_user_id: null,
    owner_team_id: null,
    created_by: null,
    visibility: "members",
    background: "",
    color_theme: "",
    archived: false,
    is_template: false,
    show_archive_lane: false,
    show_covers: true,
    link_previews_enabled: false,
    activity_visibility: { editors: true, viewers: false, readers: false },
    created_at: "",
    starred: false,
  };
  const lists = inbox.list_id ? [{ id: inbox.list_id, title: "Inbox", position: 1, archived: false, is_done: false, watching: false }] : [];
  return { board, my_role: "editor", can_see_activity: true, can_see_log: false, members: [], teams: [], watching: false, slug_aliases: [], labels: [], lists, cards: inbox.cards };
}

function toInboxCard(card: CardDetail): InboxCard {
  return { ...toSummary(card), description_excerpt: card.description.slice(0, EXCERPT_CHARS) };
}

/** The user's personal inbox: a private list of cards that only they see, with a field to add one. */
export function InboxPage() {
  const { user, setUser } = useSession();
  const { isOffline } = useOnline();
  const navigate = useNavigate();
  const confirm = useConfirm();
  const [inbox, setInbox] = useState<InboxView | null>(null);
  const [archived, setArchived] = useState<InboxCard[] | null>(null);
  const [isArchiveOpen, setIsArchiveOpen] = useState(false);
  const [error, setError] = useState("");
  const [toast, setToast] = useState("");
  const [text, setText] = useState("");
  const [cardToMove, setCardToMove] = useState<{ id: string; title: string } | null>(null);
  const addField = useRef<HTMLInputElement>(null);
  const adding = useAction();
  const beginRequest = useMemo(newestRequestGuard, []);
  const isCardOpen = useMatch("/inbox/c/:cardId") !== null;

  const load = useCallback(async () => {
    const isNewest = beginRequest();
    try {
      const loaded = await api.get<InboxView>("/inbox");
      // The service worker answers the inbox from the saved copy offline, but never keeps the archive.
      const loadedArchive = isArchiveOpen && !isOffline ? (await api.get<InboxView>("/inbox?archived=true")).cards : null;
      if (!isNewest()) return;
      setInbox(loaded);
      if (loadedArchive) setArchived(loadedArchive);
      setError("");
    } catch (e) {
      if (isNewest()) setError(errorMessage(e));
    }
  }, [isOffline, isArchiveOpen, beginRequest]);

  // Loads when the page shows, when the archive opens, and again when a card dialog closes, which
  // may have changed the card (the dialog keeps only the summary of its own changes).
  useEffect(() => {
    void load();
  }, [load, isCardOpen]);

  useEffect(() => {
    if (!toast) return;
    const timer = setTimeout(() => setToast(""), ERROR_TOAST_MS);
    return () => clearTimeout(timer);
  }, [toast]);

  // The badge of the top bar shows what this page holds.
  const openCount = inbox?.cards.length;
  useEffect(() => {
    if (user && openCount !== undefined && user.inbox_count !== openCount) setUser({ ...user, inbox_count: openCount });
  }, [user, openCount, setUser]);

  // Live updates: the page follows the inbox's stream, so that a second tab or the MCP tools show up.
  const listeners = useRef(new Set<(event: BoardEvent) => void>());
  const subscribe = useCallback((listener: (event: BoardEvent) => void) => {
    listeners.current.add(listener);
    return () => void listeners.current.delete(listener);
  }, []);
  const refetchTimer = useRef<ReturnType<typeof setTimeout>>(undefined);
  const isLive = useBoardEvents(inbox?.board_id ?? undefined, (event) => {
    listeners.current.forEach((listener) => listener(event));
    clearTimeout(refetchTimer.current);
    refetchTimer.current = setTimeout(() => void load(), REFETCH_DEBOUNCE_MS);
  });
  useEffect(() => () => clearTimeout(refetchTimer.current), []);

  const setView = useCallback<BoardContextValue["setView"]>((update) => {
    setInbox((current) => {
      if (!current) return current;
      const cards = (typeof update === "function" ? update(inboxAsBoardView(current)) : update).cards;
      const excerpts = new Map(current.cards.map((card) => [card.id, card.description_excerpt]));
      return { ...current, cards: cards.map((card) => ({ ...card, description_excerpt: excerpts.get(card.id) ?? "" })) };
    });
  }, []);

  const context = useMemo<BoardContextValue | null>(() => {
    if (!inbox) return null;
    return {
      kind: "inbox",
      view: inboxAsBoardView(inbox),
      canEdit: !isOffline,
      isOwner: false,
      canWatch: false,
      setView,
      patchBoard: () => Promise.reject(new Error("The inbox has no settings.")),
      reload: load,
      markBoardRequest: beginRequest.mark,
      showError: setToast,
      subscribe,
      archiveVersion: 0,
      archiveChanged: () => void load(),
      moveToBoard: setCardToMove,
    };
  }, [inbox, isOffline, setView, load, beginRequest, subscribe]);

  const add = (event: FormEvent) => {
    event.preventDefault();
    if (!text.trim()) return;
    void adding.run(async () => {
      const created = await api.post<CardDetail>("/inbox/cards", inboxCardText(text));
      setInbox((current) => ({ ...(current ?? NO_INBOX), board_id: created.board_id, list_id: created.list_id, cards: [toInboxCard(created), ...(current?.cards ?? [])] }));
      setText("");
      addField.current?.focus();
    });
  };

  const setArchivedState = async (card: InboxCard, isArchived: boolean) => {
    try {
      await api.patch(`/cards/${card.id}`, { archived: isArchived });
      await load();
    } catch (e) {
      setToast(errorMessage(e));
    }
  };

  const deleteCard = async (card: InboxCard) => {
    const isConfirmed = await confirm({ title: "Delete card?", message: "This deletes the card for good. This cannot be undone.", confirmLabel: "Delete card", danger: true });
    if (!isConfirmed) return;
    try {
      await api.delete(`/cards/${card.id}`);
      await load();
    } catch (e) {
      setToast(errorMessage(e));
    }
  };

  if (error && !inbox) {
    return <p className="page-message">{isOffline ? "The inbox is not saved on this device. It opens when you are back online." : error}</p>;
  }
  if (!inbox || !context) return <p className="page-message">Loading…</p>;

  return (
    <BoardContext.Provider value={context}>
      <main className="inbox-page">
        <h1>Inbox</h1>
        <p className="hint">Things to sort out later. Only you see them; move one to a board when it is ready.</p>
        <form className="inbox-add" onSubmit={add}>
          <input
            ref={addField}
            value={text}
            onChange={(e) => setText(e.target.value)}
            placeholder="Add a card, or paste an address, and press Enter"
            aria-label="Add to the inbox"
            disabled={isOffline}
            autoFocus
          />
          <button className="button primary" disabled={isOffline || adding.isBusy || !text.trim()}>
            Add
          </button>
        </form>
        <FormError message={adding.error} role="alert" />

        {inbox.cards.length === 0 ? (
          <p className="inbox-empty">Nothing here. Add what comes to mind, a thought, a task or an address to read, and sort it out later.</p>
        ) : (
          <ul className="inbox-cards">
            {inbox.cards.map((card) => (
              <InboxCardRow key={card.id} card={card} canEdit={!isOffline} onMove={setCardToMove} onArchive={(archivedCard) => void setArchivedState(archivedCard, true)} />
            ))}
          </ul>
        )}

        {(inbox.archived_count > 0 || isArchiveOpen) && (
          <section className="inbox-archive">
            <button className="link-button" aria-expanded={isArchiveOpen} onClick={() => setIsArchiveOpen((isOpen) => !isOpen)}>
              Archived ({inbox.archived_count})
            </button>
            {isArchiveOpen && isOffline && !archived && <p className="hint">The archive is not available offline.</p>}
            {isArchiveOpen && (!isOffline || archived) && (
              <ul className="inbox-cards">
                {(archived ?? []).map((card) => (
                  <li key={card.id} className="inbox-card">
                    <Link className="inbox-card-title" to={`/inbox/c/${card.id}`}>
                      {card.title}
                    </Link>
                    <div className="inbox-card-actions">
                      <button className="button" disabled={isOffline} onClick={() => void setArchivedState(card, false)}>
                        Restore
                      </button>
                      <button className="button danger" disabled={isOffline} onClick={() => void deleteCard(card)}>
                        Delete
                      </button>
                    </div>
                  </li>
                ))}
              </ul>
            )}
          </section>
        )}
        {!isLive && !isOffline && <div className="live-status">Reconnecting…</div>}
        {toast && (
          <div className="toast" role="alert">
            {toast}
          </div>
        )}
      </main>
      <Outlet />
      {cardToMove && (
        <MoveToBoardDialog
          card={cardToMove}
          fromBoard={null}
          onClose={() => setCardToMove(null)}
          onMoved={(moved) => {
            // The page is left at once, so what it would show of the card and the badge is settled here.
            setInbox((current) => current && { ...current, cards: current.cards.filter((card) => card.id !== moved.id) });
            if (user) setUser({ ...user, inbox_count: Math.max(0, (user.inbox_count ?? 1) - 1) });
            navigate(memberCardPath(moved.ref));
          }}
        />
      )}
    </BoardContext.Provider>
  );
}

interface InboxCardRowProps {
  card: InboxCard;
  canEdit: boolean;
  onMove: (card: InboxCard) => void;
  onArchive: (card: InboxCard) => void;
}

function InboxCardRow({ card, canEdit, onMove, onArchive }: InboxCardRowProps) {
  const excerpt = firstLine(card.description_excerpt);
  return (
    <li className="inbox-card">
      <Link className="inbox-card-title" to={`/inbox/c/${card.id}`}>
        {card.marker && <span className="card-marker">{card.marker} </span>}
        {card.title}
      </Link>
      {excerpt && <p className="inbox-card-excerpt">{excerpt}</p>}
      <div className="inbox-card-meta">
        {card.due_at && (
          <span className={`badge due-${dueState(card.due_at, card.due_complete)}`} title="Due date">
            <Icon name="clock" /> {formatDate(card.due_at)}
          </span>
        )}
        {card.checklist_total > 0 && (
          <span className="badge" title={`Checklist: ${card.checklist_done} of ${card.checklist_total} items done`}>
            <Icon name="checklist" /> {card.checklist_done}/{card.checklist_total}
          </span>
        )}
        {card.attachment_count > 0 && (
          <span className="badge" title={`${card.attachment_count} attachments`}>
            <Icon name="attachment" /> {card.attachment_count}
          </span>
        )}
        {card.comment_count > 0 && (
          <span className="badge" title={`${card.comment_count} comments`}>
            <Icon name="comment" /> {card.comment_count}
          </span>
        )}
      </div>
      <div className="inbox-card-actions">
        <button className="button" disabled={!canEdit} onClick={() => onMove(card)}>
          Move to board…
        </button>
        <button className="button" disabled={!canEdit} onClick={() => onArchive(card)}>
          Archive
        </button>
      </div>
    </li>
  );
}
