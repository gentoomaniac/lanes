import { DragDropContext, Droppable, type DropResult } from "@hello-pangea/dnd";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { Link, Outlet, useLocation, useMatch, useNavigate, useSearchParams } from "react-router";
import { api, errorMessage } from "../api";
import { ApiError } from "../httpResult";
import { boardBackgroundStyle } from "../backgrounds";
import { parseViewKind, rememberedViewKind, rememberViewKind, type BoardViewKind } from "../cardviews/viewKind";
import { Composer } from "../components/Composer";
import { newestRequestGuard } from "../newestRequest";
import { useOnline } from "../online";
import { useSession } from "../session";
import type { Board, BoardView, CardSummary, List, MoveResult } from "../types";
import { BoardContext, BoardDisplayContext, type BoardContextValue, type BoardDisplayContextValue, type BoardPatch } from "./BoardContext";
import { BoardPanelsProvider } from "./BoardPanels";
import { BoardCardViews } from "./BoardCardViews";
import { BoardHeader } from "./BoardHeader";
import { ArchiveButton } from "./ArchiveButton";
import { ArchiveLane } from "./ArchiveLane";
import { ListColumn } from "./ListColumn";
import { filterToParams, isFilterActive, matchesFilter, parseFilter, type CardFilter } from "./filter";
import { useBoardEvents, type BoardEvent } from "./liveUpdates";
import { moveCardLocally, moveListLocally, sortedLists } from "./model";
import { canonicalBoardPath } from "./paths";
import { rememberBoardSlug } from "./rememberedSlugs";
import { OpenSidePanel } from "./OpenSidePanel";
import "./board.css";

const ERROR_TOAST_MS = 6000;
/** Several events often arrive together (a move sends one per request); one refetch covers them. */
const REFETCH_DEBOUNCE_MS = 150;
const DUE_FILTER_REFRESH_MS = 60_000;

/** The board with this id, at whatever address the route found it by. */
export function BoardPage({ boardId }: { boardId: string }) {
  const { user } = useSession();
  const { isOffline } = useOnline();
  const location = useLocation();
  const navigate = useNavigate();
  const isSettingsOpen = useMatch({ path: "/b/:boardId/settings", end: false }) !== null;
  const [view, setView] = useState<BoardView | null>(null);
  const isLoaded = useRef(false);
  const [loadError, setLoadError] = useState<ApiError | null>(null);
  const [toast, setToast] = useState("");
  const [archiveVersion, setArchiveVersion] = useState(0);
  const archiveChanged = useCallback(() => setArchiveVersion((version) => version + 1), []);
  const [searchParams, setSearchParams] = useSearchParams();
  isLoaded.current = view !== null;
  const filter = useMemo(() => parseFilter(searchParams), [searchParams]);
  // "Overdue" and "due soon" depend on the time, so an open page re-evaluates them every minute.
  // Without a due filter nothing ticks, so the board does not re-render for nothing.
  const [now, setNow] = useState(Date.now);
  useEffect(() => {
    if (filter.due === null) return;
    setNow(Date.now());
    const timer = setInterval(() => setNow(Date.now()), DUE_FILTER_REFRESH_MS);
    return () => clearInterval(timer);
  }, [filter.due]);
  // The board view holds open cards only; archived ones are fetched apart. One list for every "From template…" menu.
  const templateCards = useMemo(() => view?.cards.filter((card) => card.is_template && !card.archived) ?? [], [view?.cards]);
  const viewParam = searchParams.get("view");
  // Without ?view= the board opens in the view the user used last on it.
  const viewKind = useMemo(() => parseViewKind(viewParam) ?? rememberedViewKind(user?.id, boardId), [viewParam, user?.id, boardId]);
  useEffect(() => {
    const kind = parseViewKind(viewParam);
    if (kind) rememberViewKind(user?.id, boardId, kind);
  }, [viewParam, user?.id, boardId]);
  const setViewKind = useCallback(
    (kind: BoardViewKind) =>
      setSearchParams(
        (current) => {
          const params = new URLSearchParams(current);
          params.set("view", kind);
          return params;
        },
        { replace: true },
      ),
    [setSearchParams],
  );
  const setFilter = useCallback(
    (next: CardFilter) => {
      const params = filterToParams(next);
      if (viewParam) params.set("view", viewParam);
      setSearchParams(params, { replace: true });
    },
    [setSearchParams, viewParam],
  );

  // The initial load, reloads and event refetches share one guard: an older answer, or one for
  // the board we left, must not replace newer state.
  const beginBoardRequest = useMemo(newestRequestGuard, []);

  // The sections below render only while a board is loaded, so they never see the null.
  const setLoadedView = useCallback<BoardContextValue["setView"]>(
    (update) => setView((current) => current && (typeof update === "function" ? update(current) : update)),
    [],
  );

  const patchBoard = useCallback(
    async (patch: BoardPatch) => {
      const updated = await api.patch<Board>(`/boards/${boardId}`, patch);
      setLoadedView((current) => ({ ...current, board: { ...current.board, ...updated } }));
    },
    [boardId, setLoadedView],
  );

  const reload = useCallback(async () => {
    const isNewest = beginBoardRequest();
    try {
      const loaded = await api.get<BoardView>(`/boards/${boardId}`);
      if (!isNewest()) return;
      setView(loaded);
      setLoadError(null);
    } catch (e) {
      if (isNewest()) setLoadError(e instanceof ApiError ? e : new ApiError(0, errorMessage(e)));
    }
  }, [boardId, beginBoardRequest]);

  useEffect(() => {
    setView(null);
    setLoadError(null);
    void reload();
  }, [reload, user?.id]);

  // People with a role see the board's slug and the card numbers in the address; it also follows
  // a renamed slug. Replaced, not pushed, so that back does not return to the form it came from.
  useEffect(() => {
    if (!view || view.board.id !== boardId || view.my_role === "reader") return;
    const pathname = canonicalBoardPath(location.pathname, view.board, view.cards);
    if (pathname === location.pathname) return;
    navigate({ pathname, search: location.search, hash: location.hash }, { replace: true, state: { boardId, boardSlug: view.board.slug } });
  }, [view, boardId, location.pathname, location.search, location.hash, navigate]);

  useEffect(() => {
    if (user && view?.board.id === boardId && view.my_role !== "reader") rememberBoardSlug(user.id, view.board.slug, boardId);
  }, [user, view?.board.id, view?.board.slug, view?.my_role, boardId]);

  // Live updates: other tabs' changes are applied by refetching, but never in the middle of a
  // drag, which would pull the cards from under the pointer.
  const listeners = useRef(new Set<(event: BoardEvent) => void>());
  const subscribe = useCallback((listener: (event: BoardEvent) => void) => {
    listeners.current.add(listener);
    return () => void listeners.current.delete(listener);
  }, []);
  const isDragging = useRef(false);
  const [isDragActive, setIsDragActive] = useState(false);
  const isRefetchQueued = useRef(false);
  const refetchTimer = useRef<ReturnType<typeof setTimeout>>(undefined);

  const refetchFromEvent = useCallback(async () => {
    if (isDragging.current) {
      isRefetchQueued.current = true;
      return;
    }
    const isNewest = beginBoardRequest();
    try {
      const loaded = await api.get<BoardView>(`/boards/${boardId}`);
      if (!isNewest()) return;
      setView(loaded);
      setLoadError(null);
    } catch (e) {
      if (!isNewest()) return;
      // The board is gone or no longer visible to this user. Other failures keep the current view,
      // unless there is none yet: the refetch outdated the first load, so nothing else would show them.
      if (e instanceof ApiError && e.status === 404) navigate("/", { state: { notice: "That board is no longer available to you." } });
      else if ((e instanceof ApiError && e.status === 401) || !isLoaded.current) setLoadError(e instanceof ApiError ? e : new ApiError(0, errorMessage(e)));
    }
  }, [boardId, navigate, beginBoardRequest]);

  // Visitors without a login read a world board but get no live stream.
  const isLive = useBoardEvents(user ? boardId : undefined, (event) => {
    listeners.current.forEach((listener) => listener(event));
    clearTimeout(refetchTimer.current);
    refetchTimer.current = setTimeout(() => void refetchFromEvent(), REFETCH_DEBOUNCE_MS);
  });
  useEffect(() => () => clearTimeout(refetchTimer.current), []);

  useEffect(() => {
    if (!toast) return;
    const timer = setTimeout(() => setToast(""), ERROR_TOAST_MS);
    return () => clearTimeout(timer);
  }, [toast]);

  // The board's theme is worn while its page (settings and cards included) is open.
  const { setBoardColorTheme } = useSession();
  const boardColorTheme = view?.board.color_theme;
  useEffect(() => {
    if (boardColorTheme === undefined) return;
    setBoardColorTheme(boardColorTheme);
    return () => setBoardColorTheme("");
  }, [boardColorTheme, setBoardColorTheme]);

  const boardTitle = view?.board.title;
  useEffect(() => {
    if (boardTitle !== undefined) document.title = `${boardTitle} | Lanes`;
    return () => {
      document.title = "Lanes";
    };
  }, [boardTitle]);

  const context = useMemo<BoardContextValue | null>(() => {
    if (!view) return null;
    return {
      kind: "board",
      view,
      // Offline the board is read-only for everyone: what the user sees is a saved copy.
      canEdit: !isOffline && (view.my_role === "editor" || view.my_role === "owner"),
      isOwner: !isOffline && view.my_role === "owner",
      canWatch: !isOffline && view.my_role !== "reader",
      setView: setLoadedView,
      patchBoard,
      reload,
      markBoardRequest: beginBoardRequest.mark,
      showError: setToast,
      subscribe,
      archiveVersion,
      archiveChanged,
    };
  }, [view, setLoadedView, patchBoard, reload, beginBoardRequest, subscribe, archiveVersion, archiveChanged, isOffline]);

  const labels = view?.labels;
  const members = view?.members;
  const display = useMemo<BoardDisplayContextValue>(() => {
    const isFiltering = isFilterActive(filter);
    const filterContext = { labels: labels ?? [], members: members ?? [], myUserId: user?.id, now };
    return {
      viewKind,
      setViewKind,
      filter,
      setFilter,
      isFiltering,
      isCardShown: (card: CardSummary) => !isFiltering || matchesFilter(card, filter, filterContext),
    };
  }, [viewKind, setViewKind, filter, setFilter, labels, members, user?.id, now]);

  if (loadError) {
    const needsLogin = loadError.status === 401;
    return (
      <p className="page-message">
        {needsLogin ? "This board is private. " : `${loadError.message}. `}
        {needsLogin ? <Link to="/login" state={{ from: location.pathname }}>Log in</Link> : <Link to="/">Back to your boards</Link>}
      </p>
    );
  }
  if (!view || !context) return <p className="page-message">Loading…</p>;

  const { canEdit } = context;

  /** Optimistic move: apply locally, tell the server, refetch if it renumbered or failed. */
  const handleDragEnd = async ({ type, draggableId, source, destination }: DropResult) => {
    setIsDragActive(false);
    try {
      if (!destination || (destination.droppableId === source.droppableId && destination.index === source.index)) return;
      if (type === "LIST") {
        setView((current) => current && moveListLocally(current, draggableId, destination.index));
        const result = await api.post<MoveResult>(`/lists/${draggableId}/move`, { index: destination.index });
        if (result.renumbered) await reload();
      } else {
        setView((current) => current && moveCardLocally(current, draggableId, destination.droppableId, destination.index));
        const result = await api.post<MoveResult>(`/cards/${draggableId}/move`, { list_id: destination.droppableId, index: destination.index });
        // A linked card may have moved into or out of a Done list, which changes what it blocks.
        const isLinked = view.cards.some((card) => card.id === draggableId && card.link_count > 0);
        if (result.renumbered || isLinked || result.automation_ran) await reload();
      }
    } catch (e) {
      setToast(errorMessage(e));
      await reload();
    } finally {
      // The drag counts as running until the server has the move, so a refetch queued meanwhile
      // cannot overwrite the optimistic update with stale positions.
      isDragging.current = false;
      if (isRefetchQueued.current) {
        isRefetchQueued.current = false;
        void refetchFromEvent();
      }
    }
  };

  const addList = async (title: string) => {
    const created = await api.post<List>(`/boards/${view.board.id}/lists`, { title });
    setView((current) => current && { ...current, lists: [...current.lists, created] });
  };

  return (
    <BoardContext.Provider value={context}>
      <BoardDisplayContext.Provider value={display}>
        <BoardPanelsProvider>
          <div className="board-page" style={isSettingsOpen ? undefined : boardBackgroundStyle(view.board.background, user?.show_board_backgrounds ?? true)}>
            {isSettingsOpen ? (
              <Outlet />
            ) : (
              <>
                <BoardHeader />
                {view.my_role === "reader" && (
                  <p className="board-notice" role="status">
                    You can read this board but not change it.{" "}
                    {user ? "Ask a member to add you if you need to edit." : <Link to="/login" state={{ from: location.pathname }}>Log in</Link>}
                  </p>
                )}
                {viewKind === "board" ? (
                  <DragDropContext
                    onDragStart={() => {
                      isDragging.current = true;
                      setIsDragActive(true);
                    }}
                    onDragEnd={(result) => void handleDragEnd(result)}
                  >
                    <Droppable droppableId="board" type="LIST" direction="horizontal">
                      {(provided) => (
                        <div ref={provided.innerRef} {...provided.droppableProps} className={`board-canvas ${isDragActive ? "dragging" : ""}`}>
                          {sortedLists(view.lists).map((list, index) => (
                            <ListColumn key={list.id} list={list} index={index} templateCards={templateCards} />
                          ))}
                          {provided.placeholder}
                          {canEdit && (
                            <div className="list-slot">
                              <div className="add-list">
                                <Composer openLabel={view.lists.length ? "Add another list" : "Add a list"} placeholder="Enter list title…" submitLabel="Add list" onSubmit={addList} />
                              </div>
                            </div>
                          )}
                          {view.board.show_archive_lane && <ArchiveLane />}
                        </div>
                      )}
                    </Droppable>
                  </DragDropContext>
                ) : (
                  <BoardCardViews kind={viewKind} />
                )}
                <OpenSidePanel />
                <ArchiveButton />
              </>
            )}
            {!isLive && !isOffline && <div className="live-status">Reconnecting…</div>}
            {toast && (
              <div className="toast" role="alert">
                {toast}
              </div>
            )}
          </div>
          {!isSettingsOpen && <Outlet />}
        </BoardPanelsProvider>
      </BoardDisplayContext.Provider>
    </BoardContext.Provider>
  );
}
