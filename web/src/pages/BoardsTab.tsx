import { useCallback, useEffect, useRef, useState, type FormEvent } from "react";
import { Link } from "react-router";
import { api, errorMessage } from "../api";
import { ConfirmVisibilityDialog } from "../components/ConfirmVisibilityDialog";
import { Dialog, DialogHeader } from "../components/Dialog";
import { Popover } from "../components/Popover";
import { UserSearch } from "../components/UserSearch";
import { VISIBILITIES, VISIBILITY_NAMES } from "../components/visibility";
import type { AdminBoard, AdminBoardPage, AdminUser, NamedRef, User, Visibility } from "../types";
import { UserFilter } from "./UserFilter";

const FILTER_DEBOUNCE_MS = 250;
const PERSONAL = "personal";

/** What the admin is doing to a board in a dialog; the other row actions need no dialog. */
type DialogKind = "join" | "delete" | "transferToTeam" | "transferToUser" | "visibility";
interface OpenDialog {
  kind: DialogKind;
  board: AdminBoard;
  /** The visibility to confirm, for the "visibility" dialog. */
  visibility?: Visibility;
}

/** All boards of the server, metadata only. Reading one needs "Join as editor", which is recorded. */
export function BoardsTab() {
  const [boards, setBoards] = useState<AdminBoard[]>([]);
  const [nextCursor, setNextCursor] = useState<string | null>(null);
  const [teams, setTeams] = useState<NamedRef[]>([]);
  const [search, setSearch] = useState("");
  const [ownerFilter, setOwnerFilter] = useState("");
  const [userFilter, setUserFilter] = useState<AdminUser | null>(null);
  const [relationFilter, setRelationFilter] = useState("");
  const [visibilityFilter, setVisibilityFilter] = useState("");
  const [archivedFilter, setArchivedFilter] = useState("");
  const [error, setError] = useState("");
  const [isLoading, setIsLoading] = useState(true);
  const [dialog, setDialog] = useState<OpenDialog | null>(null);
  // Only the newest request may fill the table, or a slow answer to an older filter would win.
  const latestRequest = useRef(0);

  useEffect(() => {
    api.get<NamedRef[]>("/admin/teams").then(setTeams, (e) => setError(errorMessage(e)));
  }, []);

  const load = useCallback(
    async (cursor: string | null) => {
      const request = ++latestRequest.current;
      const params = new URLSearchParams();
      if (search.trim()) params.set("q", search.trim());
      if (ownerFilter) params.set("owner_team_id", ownerFilter);
      if (userFilter) params.set("user_id", userFilter.id);
      if (userFilter && relationFilter) params.set("relation", relationFilter);
      if (visibilityFilter) params.set("visibility", visibilityFilter);
      if (archivedFilter) params.set("archived", archivedFilter);
      if (cursor) params.set("cursor", cursor);
      setIsLoading(true);
      try {
        const page = await api.get<AdminBoardPage>(`/admin/boards?${params}`);
        if (request !== latestRequest.current) return;
        setBoards((current) => (cursor ? [...current, ...page.boards] : page.boards));
        setNextCursor(page.next_cursor);
        setError("");
      } catch (e) {
        if (request === latestRequest.current) setError(errorMessage(e));
      } finally {
        if (request === latestRequest.current) setIsLoading(false);
      }
    },
    [search, ownerFilter, userFilter, relationFilter, visibilityFilter, archivedFilter],
  );

  useEffect(() => {
    const timer = setTimeout(() => void load(null), FILTER_DEBOUNCE_MS);
    return () => clearTimeout(timer);
  }, [load]);

  const replaceBoard = (updated: AdminBoard) => setBoards((current) => current.map((board) => (board.id === updated.id ? updated : board)));

  /** Changes a board; the response is the board as it is now. Throws when the server refuses. */
  const change = async (board: AdminBoard, body: object) => {
    replaceBoard(await api.patch<AdminBoard>(`/admin/boards/${board.id}`, body));
    setError("");
  };

  return (
    <section className="admin-section admin-boards-section stack">
      <h2>Boards</h2>
      <p className="hint">Titles and numbers only. To read a board, join it as an editor, which is recorded in the board's activity log.</p>
      <div className="invite-form board-filters">
        <label>
          Search
          <input type="search" placeholder="Board title" value={search} onChange={(e) => setSearch(e.target.value)} />
        </label>
        <label>
          Owner
          <select value={ownerFilter} onChange={(e) => setOwnerFilter(e.target.value)}>
            <option value="">All</option>
            <option value={PERSONAL}>Owned by a person</option>
            {teams.map((team) => (
              <option key={team.id} value={team.id}>
                {team.name}
              </option>
            ))}
          </select>
        </label>
        <label>
          User
          <UserFilter value={userFilter} onChange={setUserFilter} />
        </label>
        {userFilter && (
          <label>
            Role
            <select value={relationFilter} onChange={(e) => setRelationFilter(e.target.value)}>
              <option value="">Owner or member</option>
              <option value="owner">Owner</option>
              <option value="member">Member</option>
            </select>
          </label>
        )}
        <label>
          Visibility
          <select value={visibilityFilter} onChange={(e) => setVisibilityFilter(e.target.value)}>
            <option value="">All</option>
            {VISIBILITIES.map((visibility) => (
              <option key={visibility} value={visibility}>
                {VISIBILITY_NAMES[visibility]}
              </option>
            ))}
          </select>
        </label>
        <label>
          State
          <select value={archivedFilter} onChange={(e) => setArchivedFilter(e.target.value)}>
            <option value="">All</option>
            <option value="false">Open</option>
            <option value="true">Archived</option>
          </select>
        </label>
      </div>
      {error && <p className="form-error">{error}</p>}

      <table className="admin-boards">
        <thead>
          <tr>
            <th>Board</th>
            <th>Owner</th>
            <th>Visibility</th>
            <th>Members</th>
            <th>Cards</th>
            <th>Last activity</th>
            <th>
              <span className="visually-hidden">Actions</span>
            </th>
          </tr>
        </thead>
        <tbody>
          {boards.map((board) => (
            <tr key={board.id} className={board.archived ? "archived" : ""}>
              <td className="board-title-cell">
                {board.title}
                {board.archived && <span className="role-badge">archived</span>}
              </td>
              <td data-label="Owner">{board.owner_team ? `${board.owner_team.name} (team)` : board.owner_user?.name}</td>
              <td data-label="Visibility">{VISIBILITY_NAMES[board.visibility]}</td>
              <td data-label="Members">{board.member_count}</td>
              <td data-label="Cards">{board.card_count}</td>
              <td data-label="Last activity">{new Date(board.last_activity).toLocaleDateString()}</td>
              <td className="board-actions-cell">
                <BoardMenu board={board} change={(body) => change(board, body).catch((e) => setError(errorMessage(e)))} openDialog={(kind, visibility) => setDialog({ kind, board, visibility })} />
              </td>
            </tr>
          ))}
        </tbody>
      </table>
      {!isLoading && boards.length === 0 && <p className="hint">No boards match.</p>}
      {isLoading && <p className="hint">Loading…</p>}
      {nextCursor && !isLoading && (
        <button className="button" onClick={() => void load(nextCursor)}>
          Load more
        </button>
      )}

      {dialog?.kind === "join" && (
        <ConfirmJoin
          board={dialog.board}
          onClose={() => setDialog(null)}
          onJoined={(joined) => {
            replaceBoard(joined);
            setDialog(null);
          }}
        />
      )}
      {dialog?.kind === "delete" && (
        <ConfirmDelete
          board={dialog.board}
          onClose={() => setDialog(null)}
          onDeleted={() => {
            setBoards((current) => current.filter((board) => board.id !== dialog.board.id));
            setDialog(null);
          }}
        />
      )}
      {dialog?.kind === "visibility" && dialog.visibility && (
        <ConfirmVisibilityDialog
          board={dialog.board}
          next={dialog.visibility}
          onCancel={() => setDialog(null)}
          onConfirm={async () => {
            await change(dialog.board, { visibility: dialog.visibility });
            setDialog(null);
          }}
        />
      )}
      {dialog?.kind === "transferToTeam" && <TransferToTeam board={dialog.board} teams={teams} change={change} onClose={() => setDialog(null)} />}
      {dialog?.kind === "transferToUser" && <TransferToUser board={dialog.board} change={change} onClose={() => setDialog(null)} />}
    </section>
  );
}

interface BoardMenuProps {
  board: AdminBoard;
  change: (body: object) => Promise<void>;
  openDialog: (kind: DialogKind, visibility?: Visibility) => void;
}

function BoardMenu({ board, change, openDialog }: BoardMenuProps) {
  return (
    <Popover button="Actions ▾" buttonClassName="button" title={board.title} align="right">
      {(close) => {
        const run = (action: () => void) => () => {
          close();
          action();
        };
        return (
          <div className="menu">
            {board.is_member ? (
              <Link className="menu-item" to={`/b/${board.id}`} onClick={close}>
                Open
              </Link>
            ) : (
              <button className="menu-item" onClick={run(() => openDialog("join"))}>
                Join as editor…
              </button>
            )}
            <button className="menu-item" onClick={run(() => void change({ archived: !board.archived }))}>
              {board.archived ? "Restore" : "Archive"}
            </button>
            {VISIBILITIES.filter((visibility) => visibility !== board.visibility).map((visibility) => (
              <button key={visibility} className="menu-item" onClick={run(() => openDialog("visibility", visibility))}>
                Make visible to: {VISIBILITY_NAMES[visibility].toLowerCase()}
              </button>
            ))}
            <button className="menu-item" onClick={run(() => openDialog("transferToTeam"))}>
              Transfer to a team…
            </button>
            <button className="menu-item" onClick={run(() => openDialog("transferToUser"))}>
              Transfer to a person…
            </button>
            <button className="menu-item danger" onClick={run(() => openDialog("delete"))}>
              Delete…
            </button>
          </div>
        );
      }}
    </Popover>
  );
}

interface BoardDialogProps {
  board: AdminBoard;
  onClose: () => void;
}

function ConfirmJoin({ board, onClose, onJoined }: BoardDialogProps & { onJoined: (joined: AdminBoard) => void }) {
  const [error, setError] = useState("");

  const join = async () => {
    try {
      onJoined(await api.post<AdminBoard>(`/admin/boards/${board.id}/join`));
    } catch (e) {
      setError(errorMessage(e));
    }
  };

  return (
    <Dialog title="Join as editor" onClose={onClose}>
      <DialogHeader title="Join as editor" onClose={onClose} />
      <div className="dialog-body stack">
        <p>
          You become an editor of <strong>{board.title}</strong> and can read everything on it. The join is recorded in the board's
          activity log.
        </p>
        {error && <p className="form-error">{error}</p>}
        <div className="dialog-footer">
          <button className="button" onClick={onClose}>
            Cancel
          </button>
          <button className="button primary" onClick={() => void join()}>
            Join board
          </button>
        </div>
      </div>
    </Dialog>
  );
}

function ConfirmDelete({ board, onClose, onDeleted }: BoardDialogProps & { onDeleted: () => void }) {
  const [typedTitle, setTypedTitle] = useState("");
  const [error, setError] = useState("");

  const remove = async (event: FormEvent) => {
    event.preventDefault();
    try {
      await api.delete(`/admin/boards/${board.id}`);
      onDeleted();
    } catch (e) {
      setError(errorMessage(e));
    }
  };

  return (
    <Dialog title="Delete board" onClose={onClose}>
      <DialogHeader title="Delete board" onClose={onClose} />
      <form className="dialog-body stack" onSubmit={remove}>
        <p>
          This deletes <strong>{board.title}</strong> with all its lists, cards and files for good. Type the board's title to confirm.
        </p>
        <input aria-label="Board title" value={typedTitle} onChange={(e) => setTypedTitle(e.target.value)} autoFocus />
        {error && <p className="form-error">{error}</p>}
        <div className="dialog-footer">
          <button type="button" className="button" onClick={onClose}>
            Cancel
          </button>
          <button className="button danger" disabled={typedTitle !== board.title}>
            Delete board
          </button>
        </div>
      </form>
    </Dialog>
  );
}

interface ChangeDialogProps extends BoardDialogProps {
  change: (board: AdminBoard, body: object) => Promise<void>;
}

function TransferToTeam({ board, teams, change, onClose }: ChangeDialogProps & { teams: NamedRef[] }) {
  const [teamId, setTeamId] = useState(board.owner_team?.id ?? teams[0]?.id ?? "");
  const [error, setError] = useState("");

  const transfer = async (event: FormEvent) => {
    event.preventDefault();
    try {
      await change(board, { owner_team_id: teamId });
      onClose();
    } catch (e) {
      setError(errorMessage(e));
    }
  };

  return (
    <Dialog title="Transfer to a team" onClose={onClose}>
      <DialogHeader title="Transfer to a team" onClose={onClose} />
      <form className="dialog-body stack" onSubmit={transfer}>
        <label>
          New owner of {board.title}
          <select value={teamId} onChange={(e) => setTeamId(e.target.value)} required>
            {teams.map((team) => (
              <option key={team.id} value={team.id}>
                {team.name}
              </option>
            ))}
          </select>
        </label>
        <p className="hint">The previous owner stays on the board as an editor.</p>
        {error && <p className="form-error">{error}</p>}
        <div className="dialog-footer">
          <button type="button" className="button" onClick={onClose}>
            Cancel
          </button>
          <button className="button primary" disabled={!teamId || teamId === board.owner_team?.id}>
            Transfer
          </button>
        </div>
      </form>
    </Dialog>
  );
}

function TransferToUser({ board, change, onClose }: ChangeDialogProps) {
  const [owner, setOwner] = useState<User | null>(null);
  const [error, setError] = useState("");

  const confirm = async () => {
    if (!owner) return;
    try {
      await change(board, { owner_user_id: owner.id });
      onClose();
    } catch (e) {
      setError(errorMessage(e));
    }
  };

  return (
    <Dialog title="Transfer to a person" onClose={onClose}>
      <DialogHeader title="Transfer to a person" onClose={onClose} />
      <div className="dialog-body stack">
        <p>
          Choose the new owner of <strong>{board.title}</strong>. The previous owner stays on the board as an editor.
        </p>
        <UserSearch excludedUserIds={[]} onPick={setOwner} />
        {owner && (
          <p>
            Selected: <strong>{owner.name}</strong> <span className="hint">{owner.email}</span>
          </p>
        )}
        {error && <p className="form-error">{error}</p>}
        <div className="dialog-footer">
          <button className="button" onClick={onClose}>
            Cancel
          </button>
          <button className="button primary" disabled={!owner} onClick={() => void confirm()}>
            Transfer
          </button>
        </div>
      </div>
    </Dialog>
  );
}
