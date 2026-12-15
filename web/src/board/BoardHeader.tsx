import { useState } from "react";
import { api, errorMessage } from "../api";
import { AvatarStack } from "../components/Avatar";
import { Icon } from "../components/Icon";
import { InlineEdit } from "../components/InlineEdit";
import { Popover } from "../components/Popover";
import { OWNER_ONLY_NOTE, VISIBILITIES, VISIBILITY_ICONS, VISIBILITY_LABELS, VISIBILITY_NAMES } from "../components/visibility";
import { useSession } from "../session";
import type { Board } from "../types";
import { useBoard } from "./BoardContext";
import { setWatching } from "./watching";
import { BoardFilter } from "./BoardFilter";
import { BoardSettings } from "./BoardSettings";

export function BoardHeader() {
  const { view, canEdit, isOwner, canWatch, setView, showError } = useBoard();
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
        <InlineEdit label="board title" value={board.title} isReadOnly={!canEdit} onSave={(title) => void patchBoard({ title })} />
      </h1>
      {user && canWatch && (
        <button className={`board-button icon ${board.starred ? "starred" : ""}`} aria-label={board.starred ? "Unstar board" : "Star board"} title="Star" onClick={() => void toggleStar()}>
          <Icon name="star" size={16} />
        </button>
      )}
      {canWatch && (
        <button className={`board-button ${view.watching ? "active" : ""}`} aria-pressed={view.watching} title="Get notified about everything on this board" onClick={() => void toggleWatch()}>
          <Icon name="eye" /> {view.watching ? "Watching" : "Watch"}
        </button>
      )}
      {isOwner ? (
        <Popover button={visibilityBadge} buttonClassName="board-button" buttonTitle="Change visibility" title="Visibility">
          {(close) => (
            <div className="menu">
              {VISIBILITIES.map((option) => (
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
        <span className="board-button static" title={user ? OWNER_ONLY_NOTE : undefined}>
          {visibilityBadge}
        </span>
      )}
      <span className="spacer" />
      <BoardFilter />
      {/* Only yourself says nothing: the top bar already shows you. Phones hide it for logged-in people, who have the
          top bar and the board menu (see board.css). */}
      {view.members.some((member) => member.user_id !== user?.id) && (
        <span className={user ? "board-members hide-on-phone" : "board-members"}>
          <AvatarStack people={view.members} max={5} />
        </span>
      )}
      {canWatch && (
        <button className="board-button icon" aria-label="Board menu" title="Board menu" onClick={() => setIsSettingsOpen(true)}>
          <Icon name="more" size={16} />
        </button>
      )}
      {isSettingsOpen && <BoardSettings onClose={() => setIsSettingsOpen(false)} />}
    </header>
  );
}
