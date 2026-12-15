import { DragDropContext, Droppable, type DropResult } from "@hello-pangea/dnd";
import { useCallback, useEffect, useMemo, useState } from "react";
import { Link, Outlet, useLocation, useParams } from "react-router";
import { api, ApiError, errorMessage } from "../api";
import { backgroundStyle } from "../backgrounds";
import { Composer } from "../components/Composer";
import { useSession } from "../session";
import type { BoardView, List, MoveResult } from "../types";
import { BoardContext, type BoardContextValue } from "./BoardContext";
import { BoardHeader } from "./BoardHeader";
import { ListColumn } from "./ListColumn";
import { moveCardLocally, moveListLocally, sortedLists } from "./model";
import "./board.css";

const ERROR_TOAST_MS = 6000;

export function BoardPage() {
  const { boardId } = useParams();
  const { user } = useSession();
  const location = useLocation();
  const [view, setView] = useState<BoardView | null>(null);
  const [loadError, setLoadError] = useState<ApiError | null>(null);
  const [toast, setToast] = useState("");

  const reload = useCallback(async () => {
    try {
      setView(await api.get<BoardView>(`/boards/${boardId}`));
      setLoadError(null);
    } catch (e) {
      setLoadError(e instanceof ApiError ? e : new ApiError(0, errorMessage(e)));
    }
  }, [boardId]);

  useEffect(() => {
    setView(null);
    void reload();
  }, [reload, user?.id]);

  useEffect(() => {
    if (!toast) return;
    const timer = setTimeout(() => setToast(""), ERROR_TOAST_MS);
    return () => clearTimeout(timer);
  }, [toast]);

  useEffect(() => {
    if (view) document.title = `${view.board.title} | Lanes`;
    return () => {
      document.title = "Lanes";
    };
  }, [view?.board.title]);

  const context = useMemo<BoardContextValue | null>(() => {
    if (!view) return null;
    return {
      view,
      canEdit: view.my_role !== "observer",
      isAdmin: view.my_role === "admin",
      // Everything below BoardPage renders only while the view is loaded, so it never sees null.
      setView: setView as BoardContextValue["setView"],
      reload,
      showError: setToast,
    };
  }, [view, reload]);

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
    if (!destination || (destination.droppableId === source.droppableId && destination.index === source.index)) return;
    try {
      if (type === "LIST") {
        setView((current) => current && moveListLocally(current, draggableId, destination.index));
        const result = await api.post<MoveResult>(`/lists/${draggableId}/move`, { index: destination.index });
        if (result.renumbered) await reload();
      } else {
        setView((current) => current && moveCardLocally(current, draggableId, destination.droppableId, destination.index));
        const result = await api.post<MoveResult>(`/cards/${draggableId}/move`, { list_id: destination.droppableId, index: destination.index });
        if (result.renumbered) await reload();
      }
    } catch (e) {
      setToast(errorMessage(e));
      await reload();
    }
  };

  const addList = async (title: string) => {
    const created = await api.post<List>(`/boards/${view.board.id}/lists`, { title });
    setView((current) => current && { ...current, lists: [...current.lists, created] });
  };

  return (
    <BoardContext.Provider value={context}>
      <div className="board-page" style={backgroundStyle(view.board.background)}>
        <BoardHeader />
        <DragDropContext onDragEnd={(result) => void handleDragEnd(result)}>
          <Droppable droppableId="board" type="LIST" direction="horizontal">
            {(provided) => (
              <div ref={provided.innerRef} {...provided.droppableProps} className="board-canvas">
                {sortedLists(view.lists).map((list, index) => (
                  <ListColumn key={list.id} list={list} index={index} />
                ))}
                {provided.placeholder}
                {canEdit && (
                  <div className="list-slot">
                    <div className="add-list">
                      <Composer openLabel={view.lists.length ? "Add another list" : "Add a list"} placeholder="Enter list title…" submitLabel="Add list" onSubmit={addList} />
                    </div>
                  </div>
                )}
              </div>
            )}
          </Droppable>
        </DragDropContext>
        {toast && (
          <div className="toast" role="alert">
            {toast}
          </div>
        )}
      </div>
      <Outlet />
    </BoardContext.Provider>
  );
}
