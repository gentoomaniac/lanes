import { useCallback, useEffect, useRef, useState } from "react";
import { useLocation, useNavigate } from "react-router";
import { api, errorMessage } from "../api";
import { useConfirm } from "../components/Confirm";
import type { ArchiveKind, ArchivedCard, ArchivedList, ArchivedPage, CardDetail } from "../types";
import { useBoard } from "./BoardContext";
import { toSummary, upsertCard } from "./model";

const PAGE_SIZE = 50;
const MAX_PAGE_SIZE = 200;
/** Events often come in bursts (a move sends several); one refetch covers them. */
const REFRESH_DEBOUNCE_MS = 200;

interface ArchiveItems {
  cards: ArchivedCard;
  lists: ArchivedList;
}

/**
 * The archived cards or lists of the board that contain `query`, a page at a time. It follows
 * the board: other tabs' events refetch it, and so does `archiveChanged` for this tab's own
 * changes (the stream does not echo them).
 */
export function useArchived<K extends ArchiveKind>(kind: K, query: string) {
  const { view, subscribe, showError, archiveVersion } = useBoard();
  const boardId = view.board.id;
  const [items, setItems] = useState<ArchiveItems[K][]>([]);
  const [next, setNext] = useState<string | null>(null);
  const [isLoading, setIsLoading] = useState(true);
  // Answers that arrive after a newer request was sent are dropped.
  const latestRequest = useRef(0);
  const loadedCount = useRef(0);

  const fetchPage = useCallback(
    (params: Record<string, string>) => api.get<ArchivedPage>(`/boards/${boardId}/archived?${new URLSearchParams({ kind, q: query, ...params })}`),
    [boardId, kind, query],
  );

  /**
   * Refetches what is shown: as many items as are loaded, up to one page of at most
   * MAX_PAGE_SIZE. Past that the list collapses to those items, and `next` still points at the
   * rest, so "Show more" continues where the list now ends and nothing is lost.
   */
  const refresh = useCallback(async () => {
    const request = ++latestRequest.current;
    try {
      const page = await fetchPage({ limit: String(Math.min(Math.max(loadedCount.current, PAGE_SIZE), MAX_PAGE_SIZE)) });
      if (request !== latestRequest.current) return;
      loadedCount.current = page[kind].length;
      setItems(page[kind] as ArchiveItems[K][]);
      setNext(page.next);
    } catch (e) {
      if (request === latestRequest.current) showError(errorMessage(e));
    } finally {
      if (request === latestRequest.current) setIsLoading(false);
    }
  }, [fetchPage, kind, showError]);

  useEffect(() => {
    loadedCount.current = 0;
    setIsLoading(true);
    void refresh();
  }, [refresh]);

  const shownArchiveVersion = useRef(archiveVersion);
  useEffect(() => {
    if (shownArchiveVersion.current === archiveVersion) return;
    shownArchiveVersion.current = archiveVersion;
    void refresh();
  }, [archiveVersion, refresh]);

  useEffect(() => {
    let timer: ReturnType<typeof setTimeout> | undefined;
    const unsubscribe = subscribe(() => {
      clearTimeout(timer);
      timer = setTimeout(() => void refresh(), REFRESH_DEBOUNCE_MS);
    });
    return () => {
      unsubscribe();
      clearTimeout(timer);
    };
  }, [subscribe, refresh]);

  const loadMore = async () => {
    if (!next) return;
    const request = ++latestRequest.current;
    try {
      const page = await fetchPage({ before: next });
      if (request !== latestRequest.current) return;
      loadedCount.current += page[kind].length;
      setItems((current) => [...current, ...(page[kind] as ArchiveItems[K][])]);
      setNext(page.next);
    } catch (e) {
      showError(errorMessage(e));
    }
  };

  const remove = (id: string) => setItems((current) => current.filter((item) => item.id !== id));

  return { items, hasMore: next !== null, isLoading, loadMore, remove, refresh };
}

/** Opens a card in the card dialog, keeping the filter of the URL query. */
export function useOpenCard(): (cardId: string) => void {
  const { view } = useBoard();
  const navigate = useNavigate();
  const { search } = useLocation();
  return (cardId) => navigate({ pathname: `/b/${view.board.id}/c/${cardId}`, search });
}

export const cardCountLabel = (count: number) => (count === 1 ? "1 card" : `${count} cards`);

interface ArchiveActionsProps {
  kind: ArchiveKind;
  item: ArchivedCard | ArchivedList;
  /** Called once the item is no longer in the archive. */
  onGone: (id: string) => void;
}

/** Restore and "Delete for good", for editors. Restoring and deleting both take the item out of the archive. */
export function ArchiveActions({ kind, item, onGone }: ArchiveActionsProps) {
  const { canEdit, setView, reload, showError, archiveChanged } = useBoard();
  const confirm = useConfirm();
  if (!canEdit) return null;

  /** The action says whether it took the item out of the archive (it does not when the user declines). */
  const attempt = async (action: () => Promise<boolean>) => {
    try {
      if (await action()) {
        onGone(item.id);
        archiveChanged(); // the other view of the archive
      }
    } catch (e) {
      showError(errorMessage(e));
    }
  };

  const restore = () =>
    attempt(async () => {
      if (kind === "cards") {
        const restored = await api.patch<CardDetail>(`/cards/${item.id}`, { archived: false });
        setView((current) => ({ ...current, cards: upsertCard(current.cards, toSummary(restored)) }));
      } else {
        await api.patch(`/lists/${item.id}`, { archived: false });
        await reload(); // the list brings its cards back
      }
      return true;
    });

  const deleteForGood = () =>
    attempt(async () => {
      const isCard = kind === "cards";
      const confirmed = await confirm({
        title: isCard ? "Delete card?" : "Delete list?",
        message: isCard ? `This deletes the card "${item.title}" for good.` : `This deletes the list "${item.title}" and all its cards for good.`,
        confirmLabel: isCard ? "Delete card" : "Delete list",
        danger: true,
      });
      if (!confirmed) return false;
      await api.delete(`/${kind}/${item.id}`);
      return true;
    });

  return (
    <span className="archive-actions">
      <button className="button" onClick={() => void restore()}>
        Restore
      </button>
      <button className="button danger" onClick={() => void deleteForGood()}>
        Delete for good
      </button>
    </span>
  );
}
