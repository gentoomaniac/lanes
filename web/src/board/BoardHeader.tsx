import { useState } from "react";
import { api, errorMessage } from "../api";
import { ViewSwitch } from "../cardviews/ViewSwitch";
import { ConfirmVisibilityDialog } from "../components/ConfirmVisibilityDialog";
import { Icon } from "../components/Icon";
import { InlineEdit } from "../components/InlineEdit";
import { Popover } from "../components/Popover";
import { OWNER_ONLY_NOTE, VISIBILITIES, VISIBILITY_ICONS, VISIBILITY_LABELS, VISIBILITY_NAMES } from "../components/visibility";
import { useSession } from "../session";
import type { Board, Visibility } from "../types";
import { useBoard } from "./BoardContext";
import { setWatching } from "./watching";
import { BoardFilter } from "./BoardFilter";
import { BoardMembers } from "./BoardMembers";
import { BoardSettings } from "./BoardSettings";

export function BoardHeader() {
  const { view, canEdit, isOwner, canWatch, setView, showError, settings, setSettings, viewKind, setViewKind } = useBoard();
  const { user } = useSession();
  const { board } = view;

  // The visibility waiting for the owner's confirmation.
  const [pendingVisibility, setPendingVisibility] = useState<Visibility | null>(null);

  const patchBoard = async (patch: Partial<Pick<Board, "title">>) => {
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
      <Icon name={VISIBILITY_ICONS[board.visibility]} /> <span className="board-button-label">{VISIBILITY_NAMES[board.visibility]}</span>
    </>
  );

  return (
    <header className="board-header">
      <h1 className="board-title">
        <InlineEdit label="board title" value={board.title} isReadOnly={!canEdit} onSave={(title) => void patchBoard({ title })} />
      </h1>
      {board.is_template && (
        <span className="board-template-badge" title="New boards can be made from this board">
          Template
        </span>
      )}
      <span className="spacer" />
      {/* Only yourself says nothing: the top bar already shows you. Phones hide it for logged-in people, who have the
          top bar and the board menu (see board.css). */}
      {view.members.some((member) => member.user_id !== user?.id) && (
        <span className={user ? "board-members hide-on-phone" : "board-members"}>
          <BoardMembers onManage={() => setSettings({ section: "people" })} />
        </span>
      )}
      <ViewSwitch
        label="View"
        options={[
          { value: "board", label: "Board", icon: "board" },
          { value: "table", label: "Table", icon: "table" },
          { value: "calendar", label: "Calendar", icon: "calendar" },
        ]}
        value={viewKind}
        onChange={setViewKind}
      />
      <BoardFilter />
      {user && canWatch && (
        <button className={`board-button icon ${board.starred ? "starred" : ""}`} aria-label={board.starred ? "Unstar board" : "Star board"} title="Star" onClick={() => void toggleStar()}>
          <Icon name="star" size={16} />
        </button>
      )}
      {/* An icon button, not a menu entry: one click, and the filled state shows whether you watch. */}
      {canWatch && (
        <button
          className={`board-button icon ${view.watching ? "active" : ""}`}
          aria-label={view.watching ? "Stop watching board" : "Watch board"}
          aria-pressed={view.watching}
          title={view.watching ? "Watching: you are notified about everything on this board" : "Watch: get notified about everything on this board"}
          onClick={() => void toggleWatch()}
        >
          <Icon name="eye" size={16} />
        </button>
      )}
      {isOwner ? (
        <Popover button={visibilityBadge} buttonClassName="board-button" buttonTitle="Change visibility" title="Visibility" align="right">
          {(close) => (
            <div className="menu">
              {VISIBILITIES.map((option) => (
                <button
                  key={option}
                  className="menu-item"
                  onClick={() => {
                    close();
                    if (option !== board.visibility) setPendingVisibility(option);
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
      {canWatch && (
        <button className="board-button icon" aria-label="Board menu" title="Board menu" onClick={() => setSettings({})}>
          <Icon name="more" size={16} />
        </button>
      )}
      {pendingVisibility && (
        <ConfirmVisibilityDialog
          board={board}
          next={pendingVisibility}
          onCancel={() => setPendingVisibility(null)}
          onConfirm={async () => {
            const updated = await api.patch<Board>(`/boards/${board.id}`, { visibility: pendingVisibility });
            setView((current) => ({ ...current, board: { ...current.board, ...updated } }));
            setPendingVisibility(null);
          }}
        />
      )}
      {settings && <BoardSettings section={settings.section} onClose={() => setSettings(null)} />}
    </header>
  );
}
