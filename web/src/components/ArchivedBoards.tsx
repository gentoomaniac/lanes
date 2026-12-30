import { Link } from "react-router";
import { api } from "../api";
import type { ArchivedBoard } from "../types";
import { useAction } from "../useAction";
import type { Load } from "../useLoad";
import { boardPath } from "../board/paths";
import { useConfirm } from "./Confirm";
import { FormError } from "./FormError";

/**
 * The closed boards of the user, to open, restore or (for the owner) delete for good. The page
 * owns the load, so that its live updates can reload the list too.
 */
export function ArchivedBoards({ archive, onRestored }: { archive: Load<ArchivedBoard[] | null>; onRestored: () => void }) {
  const { data: boards, setData: setBoards, error: loadError } = archive;
  const { run: attempt, error: actionError } = useAction();
  const error = actionError || loadError;
  const confirm = useConfirm();

  const restore = (board: ArchivedBoard) =>
    attempt(async () => {
      await api.patch(`/boards/${board.id}`, { archived: false });
      setBoards((current) => current && current.filter((other) => other.id !== board.id));
      onRestored();
    });

  const remove = (board: ArchivedBoard) =>
    attempt(async () => {
      const confirmed = await confirm({
        title: "Delete board?",
        message: "This deletes the board with all its lists and cards for good.",
        confirmLabel: "Delete board",
        danger: true,
        requireText: board.title,
      });
      if (!confirmed) return;
      await api.delete(`/boards/${board.id}`);
      setBoards((current) => current && current.filter((other) => other.id !== board.id));
    });

  return (
    <>
      <FormError message={error} />
      {!boards ? (
        <p className="hint">Loading…</p>
      ) : boards.length === 0 ? (
        <p className="hint">No archived boards.</p>
      ) : (
        <ul className="archived-list">
          {boards.map((board) => (
            <li key={board.id} className="archived-row">
              <Link to={boardPath(board, board.my_role)} className="archived-title">
                {board.title}
              </Link>
              {(board.my_role === "editor" || board.my_role === "owner") && (
                <button className="button" onClick={() => void restore(board)}>
                  Restore
                </button>
              )}
              {board.my_role === "owner" && (
                <button className="button danger" onClick={() => void remove(board)}>
                  Delete
                </button>
              )}
            </li>
          ))}
        </ul>
      )}
    </>
  );
}
