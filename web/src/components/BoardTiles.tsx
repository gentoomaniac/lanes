import { Link } from "react-router";
import { api } from "../api";
import { boardBackgroundStyle } from "../backgrounds";
import { boardPath } from "../board/paths";
import { useSession } from "../session";
import type { Board } from "../types";
import "./board-tiles.css";

interface BoardTilesProps {
  boards: Board[];
  /** Called after a star was toggled so that the page can reload its boards. */
  onChanged: () => void;
  /** Shows a trailing "Create new board" tile. */
  onCreate?: () => void;
  /** Team names by team id: team boards then show "(team name)" after their title. */
  teamNames?: Map<string, string>;
  /** Whether the user has a role on these boards; the recently viewed ones may be boards that are merely readable, which have no slug address. */
  areMemberBoards?: boolean;
}

export function BoardTiles({ boards, onChanged, onCreate, teamNames, areMemberBoards = true }: BoardTilesProps) {
  const { user } = useSession();
  const areBackgroundsShown = user?.show_board_backgrounds ?? true;
  const toggleStar = async (board: Board) => {
    await (board.starred ? api.delete(`/boards/${board.id}/star`) : api.put(`/boards/${board.id}/star`));
    onChanged();
  };

  return (
    <div className="tiles">
      {boards.map((board) => (
        <div key={board.id} className={`tile ${areBackgroundsShown ? "" : "tile-plain"}`} style={boardBackgroundStyle(board.background, areBackgroundsShown)}>
          <Link to={boardPath(board, areMemberBoards ? "viewer" : undefined)} className="tile-link">
            <span className="tile-title">
              {board.title}
              {board.is_template && <span className="tile-template">Template</span>}
              {board.owner_team_id && teamNames?.has(board.owner_team_id) && (
                <span className="tile-team"> ({teamNames.get(board.owner_team_id)})</span>
              )}
            </span>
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
