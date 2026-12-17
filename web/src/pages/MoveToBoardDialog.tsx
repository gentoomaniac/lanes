import { useMemo, useState } from "react";
import { api } from "../api";
import { sortedLists } from "../board/model";
import { Dialog, DialogHeader } from "../components/Dialog";
import { FormError } from "../components/FormError";
import { newestRequestGuard } from "../newestRequest";
import type { Board, BoardGroups, BoardView, CardDetail } from "../types";
import { useAction } from "../useAction";
import { useLoad } from "../useLoad";

interface MoveToBoardDialogProps {
  card: { id: string; title: string };
  onClose: () => void;
  /** Called with the card as it is on the board, after it moved. */
  onMoved: (card: CardDetail) => void;
}

/** The boards of every group the user belongs to, once each; closed boards and templates cannot take a card. */
function boardsOf(groups: BoardGroups): Board[] {
  const all = [...groups.personal, ...groups.teams.flatMap((group) => group.boards), ...groups.shared];
  const seen = new Set<string>();
  return all.filter((board) => !board.archived && !board.is_template && !seen.has(board.id) && seen.add(board.id));
}

/**
 * Moves a card out of the inbox: pick a board where you are an editor, a list of it and the place
 * in it. It says what changes, because this is the step from a private card to a shared one.
 */
export function MoveToBoardDialog({ card, onClose, onMoved }: MoveToBoardDialogProps) {
  const { data: groups, error: loadError } = useLoad<BoardGroups>("/boards");
  const { run, error: moveError, isBusy } = useAction();
  const [query, setQuery] = useState("");
  const [target, setTarget] = useState<BoardView | null>(null);
  const [listId, setListId] = useState("");
  const [placement, setPlacement] = useState<"top" | "bottom">("bottom");

  const beginPick = useMemo(newestRequestGuard, []);
  const boards = useMemo(() => (groups ? boardsOf(groups) : []), [groups]);
  const shown = boards.filter((board) => board.title.toLowerCase().includes(query.trim().toLowerCase()));
  const openLists = target ? sortedLists(target.lists).filter((list) => !list.archived) : [];
  const canMoveThere = target !== null && (target.my_role === "editor" || target.my_role === "owner");

  // The role of the user is only known from the board itself: the listing has none.
  const pickBoard = async (board: Board) => {
    setTarget(null);
    // Only the board picked last counts: an answer for an earlier pick arrives late and is dropped.
    const isNewest = beginPick();
    await run(async () => {
      const view = await api.get<BoardView>(`/boards/${board.id}`);
      if (!isNewest()) return;
      setTarget(view);
      setListId(sortedLists(view.lists).find((list) => !list.archived)?.id ?? "");
    });
  };

  const move = () =>
    run(async () => {
      const moved = await api.post<CardDetail>(`/inbox/cards/${card.id}/move`, { list_id: listId, placement });
      onMoved(moved);
    });

  return (
    <Dialog title="Move to board" onClose={onClose}>
      <DialogHeader title="Move to board" onClose={onClose} />
      <div className="dialog-body stack">
        <p>
          Move “{card.title}” to a board where you are an editor. It keeps its description, checklists, files and comments, gets the next number of that board, and leaves your inbox.
        </p>
        <label>
          Find a board
          <input type="search" value={query} onChange={(e) => setQuery(e.target.value)} placeholder="Board title" autoFocus />
        </label>
        <ul className="picker-list move-board-list">
          {shown.map((board) => (
            <li key={board.id}>
              <button className={`menu-item ${target?.board.id === board.id ? "selected" : ""}`} aria-pressed={target?.board.id === board.id} onClick={() => void pickBoard(board)}>
                {board.title}
              </button>
            </li>
          ))}
          {groups && shown.length === 0 && <li className="hint">No board of that name.</li>}
        </ul>
        {target && !canMoveThere && <p className="form-error">You can only read “{target.board.title}”. Ask an editor of it, or pick another board.</p>}
        {target && canMoveThere && (
          <>
            <div className="row">
              <label>
                List
                <select value={listId} onChange={(e) => setListId(e.target.value)}>
                  {openLists.map((list) => (
                    <option key={list.id} value={list.id}>
                      {list.title}
                    </option>
                  ))}
                </select>
              </label>
              <label>
                Place
                <select value={placement} onChange={(e) => setPlacement(e.target.value as "top" | "bottom")}>
                  <option value="bottom">At the bottom</option>
                  <option value="top">At the top</option>
                </select>
              </label>
            </div>
            {openLists.length === 0 && <p className="form-error">This board has no open list. Add one first.</p>}
            <p className="hint">
              Labels and members do not carry over: the card has none. The card, <strong>its whole history, its comments</strong> (with their @-mentions, whose people were never notified while the card
              was private) <strong>and its files</strong> become visible to everyone who can read “{target.board.title}”
              {target.board.visibility === "world" && <strong>, which is public: anyone with its link</strong>}.
            </p>
          </>
        )}
        <FormError message={moveError || loadError} role="alert" />
        <div className="dialog-footer">
          <button className="button" onClick={onClose}>
            Cancel
          </button>
          <button className="button danger" disabled={!canMoveThere || !listId || isBusy} onClick={() => void move()}>
            {target ? `Move to ${target.board.title}` : "Move"}
          </button>
        </div>
      </div>
    </Dialog>
  );
}
