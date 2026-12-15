import { useState } from "react";
import { api, errorMessage } from "../api";
import { AvatarStack } from "../components/Avatar";
import { VISIBILITY_LABELS } from "../components/CreateBoardDialog";
import { Icon } from "../components/Icon";
import { InlineEdit } from "../components/InlineEdit";
import { Popover } from "../components/Popover";
import { useSession } from "../session";
import type { Board, Visibility } from "../types";
import { useBoard } from "./BoardContext";
import { setWatching } from "./watching";
import { BoardFilter } from "./BoardFilter";
import { BoardSettings } from "./BoardSettings";

const VISIBILITY_ICONS: Record<Visibility, "lock" | "team" | "globe"> = { private: "lock", team: "team", public: "globe" };
const VISIBILITY_NAMES: Record<Visibility, string> = { private: "Private", team: "Team", public: "Public" };

export function BoardHeader() {
  const { view, isAdmin, canWatch, setView, showError } = useBoard();
  const { user } = useSession();
  const { board } = view;
  const [isSettingsOpen, setIsSettingsOpen] = useState(false);

  const patchBoard = async (patch: Partial<Pick<Board, "title" | "visibility">>) => {
    try {
      const updated = await api.patch<Board>(`/boards/${board.id}`, patch);
      setView((current) => ({ ...current, board: { ...current.board, ...updated } }));
    } catch (e) {
      showError(errorMessage(e));
    }
  };

  const toggleStar = async () => {
    setView((current) => ({ ...current, board: { ...current.board, starred: !board.starred } }));
    try {
      await (board.starred ? api.delete(`/boards/${board.id}/star`) : api.put(`/boards/${board.id}/star`));
    } catch (e) {
      setView((current) => ({ ...current, board: { ...current.board, starred: board.starred } }));
      showError(errorMessage(e));
    }
  };

  const toggleWatch = async () => {
    const isWatching = !view.watching;
    setView((current) => ({ ...current, watching: isWatching }));
    try {
      await setWatching("boards", board.id, isWatching);
    } catch (e) {
      setView((current) => ({ ...current, watching: !isWatching }));
      showError(errorMessage(e));
    }
  };

  const visibilityBadge = (
    <>
      <Icon name={VISIBILITY_ICONS[board.visibility]} /> {VISIBILITY_NAMES[board.visibility]}
    </>
  );

  return (
    <header className="board-header">
      <h1 className="board-title">
        <InlineEdit label="board title" value={board.title} isReadOnly={!isAdmin} onSave={(title) => void patchBoard({ title })} />
      </h1>
      {user && (
        <button className={`board-button icon ${board.starred ? "starred" : ""}`} aria-label={board.starred ? "Unstar board" : "Star board"} title="Star" onClick={() => void toggleStar()}>
          <Icon name="star" size={16} />
        </button>
      )}
      {canWatch && (
        <button className={`board-button ${view.watching ? "active" : ""}`} aria-pressed={view.watching} title="Get notified about everything on this board" onClick={() => void toggleWatch()}>
          <Icon name="eye" /> {view.watching ? "Watching" : "Watch"}
        </button>
      )}
      {isAdmin ? (
        <Popover button={visibilityBadge} buttonClassName="board-button" buttonTitle="Change visibility" title="Visibility">
          {(close) => (
            <div className="menu">
              {(Object.keys(VISIBILITY_LABELS) as Visibility[])
                .filter((option) => option !== "team" || board.team_id !== null)
                .map((option) => (
                  <button
                    key={option}
                    className="menu-item"
                    onClick={() => {
                      close();
                      void patchBoard({ visibility: option });
                    }}
                  >
                    <Icon name={VISIBILITY_ICONS[option]} /> {VISIBILITY_LABELS[option]}
                    {option === board.visibility && " ✓"}
                  </button>
                ))}
            </div>
          )}
        </Popover>
      ) : (
        <span className="board-button static">{visibilityBadge}</span>
      )}
      <span className="spacer" />
      <BoardFilter />
      <AvatarStack people={view.members} max={5} />
      {user && (
        <button className="board-button icon" aria-label="Board menu" title="Board menu" onClick={() => setIsSettingsOpen(true)}>
          <Icon name="more" size={16} />
        </button>
      )}
      {isSettingsOpen && <BoardSettings onClose={() => setIsSettingsOpen(false)} />}
    </header>
  );
}
