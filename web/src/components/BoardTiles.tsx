import { Link } from "react-router";
import { api } from "../api";
import { backgroundStyle } from "../backgrounds";
import type { Board } from "../types";
import "./board-tiles.css";

interface BoardTilesProps {
  boards: Board[];
  /** Called after a star was toggled so that the page can reload its boards. */
  onChanged: () => void;
  /** Shows a trailing "Create new board" tile. */
  onCreate?: () => void;
}

export function BoardTiles({ boards, onChanged, onCreate }: BoardTilesProps) {
  const toggleStar = async (board: Board) => {
    await (board.starred ? api.delete(`/boards/${board.id}/star`) : api.put(`/boards/${board.id}/star`));
    onChanged();
  };

  return (
    <div className="tiles">
      {boards.map((board) => (
        <div key={board.id} className="tile" style={backgroundStyle(board.background)}>
          <Link to={`/b/${board.id}`} className="tile-link">
            <span className="tile-title">{board.title}</span>
          </Link>
          <button className={`tile-star ${board.starred ? "starred" : ""}`} aria-label={board.starred ? "Unstar board" : "Star board"} onClick={() => void toggleStar(board)}>
            {board.starred ? "★" : "☆"}
          </button>
        </div>
      ))}
      {onCreate && (
        <button className="tile tile-create" onClick={onCreate}>
          Create new board
        </button>
      )}
    </div>
  );
}
