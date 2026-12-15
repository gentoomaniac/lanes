import { useEffect, useRef, useState, type ReactNode, type RefObject } from "react";
import { Link, useNavigate } from "react-router";
import { api } from "../api";
import { Avatar } from "../components/Avatar";
import { BackgroundPicker } from "../components/BackgroundPicker";
import { useConfirm } from "../components/Confirm";
import { Dialog, DialogHeader } from "../components/Dialog";
import { LinkTypeEditor } from "../components/LinkTypeEditor";
import { UserSearch } from "../components/UserSearch";
import { OWNER_ONLY_NOTE, VISIBILITIES, VISIBILITY_LABELS } from "../components/visibility";
import { useSession } from "../session";
import type { ArchivedItems, BackgroundPhoto, Board, BoardTeam, CardDetail, MemberRole, Team, Visibility } from "../types";
import { useAttempt, useBoard } from "./BoardContext";
import { LabelList } from "./LabelList";
import { toSummary, upsertCard } from "./model";
import { TransferBoardDialog } from "./TransferBoardDialog";
import "./board-settings.css";

const ROLES: MemberRole[] = ["editor", "viewer"];

function Section({ title, sectionRef, children }: { title: string; sectionRef?: RefObject<HTMLElement>; children: ReactNode }) {
  return (
    <section className="settings-section" ref={sectionRef}>
      <h3>{title}</h3>
      {children}
    </section>
  );
}

/** `section` names the part to scroll to when the dialog opens. */
export function BoardSettings({ section, onClose }: { section?: "people"; onClose: () => void }) {
  const { view, isOwner, canEdit, setView, reload } = useBoard();
  const { user } = useSession();
  const attempt = useAttempt();
  const confirm = useConfirm();
  const navigate = useNavigate();
  const boardId = view.board.id;
  const [myTeams, setMyTeams] = useState<Team[]>([]);
  const [isTransferOpen, setIsTransferOpen] = useState(false);

  const peopleSection = useRef<HTMLElement>(null);
  useEffect(() => {
    if (section === "people") peopleSection.current?.scrollIntoView({ block: "nearest" });
  }, [section]);

  useEffect(() => {
    if (canEdit) api.get<Team[]>("/teams").then(setMyTeams, () => setMyTeams([]));
  }, [canEdit]);

  const [photos, setPhotos] = useState<BackgroundPhoto[]>([]);
  const loadPhotos = () => api.get<BackgroundPhoto[]>(`/boards/${boardId}/background-photos`).then(setPhotos, () => setPhotos([]));
  useEffect(() => {
    if (canEdit) void loadPhotos();
  }, [canEdit, boardId]);

  const changeBackground = (background: string) =>
    attempt(async () => {
      const updated = await api.patch<Board>(`/boards/${boardId}`, { background });
      setView((current) => ({ ...current, board: { ...current.board, ...updated } }));
      await loadPhotos(); // which photo is in use decides what can be deleted
    });

  const photoInput = useRef<HTMLInputElement>(null);
  const uploadPhoto = (file: File) =>
    attempt(async () => {
      const updated = await api.upload<Board>(`/boards/${boardId}/background-image`, file, () => {});
      setView((current) => ({ ...current, board: { ...current.board, ...updated } }));
      await loadPhotos();
    });

  const removePhoto = (photo: BackgroundPhoto) =>
    attempt(async () => {
      await api.delete(`/background-photos/${photo.id}`);
      await loadPhotos();
    });

  const changeVisibility = (visibility: Visibility) =>
    attempt(async () => {
      const updated = await api.patch<Board>(`/boards/${boardId}`, { visibility });
      setView((current) => ({ ...current, board: { ...current.board, ...updated } }));
    });

  const changeRole = (userId: string, role: string) =>
    attempt(async () => {
      await api.patch(`/boards/${boardId}/members/${userId}`, { role });
      await reload();
    });

  const addMember = (userId: string, role: MemberRole) =>
    attempt(async () => {
      await api.post(`/boards/${boardId}/members`, { user_id: userId, role });
      await reload();
    });

  const removeMember = (userId: string) =>
    attempt(async () => {
      const isSelf = userId === user?.id;
      const confirmed = await confirm({
        title: isSelf ? "Leave board?" : "Remove member?",
        message: isSelf ? "You lose access to this board." : "This member loses access to the board.",
        confirmLabel: isSelf ? "Leave board" : "Remove member",
        danger: true,
      });
      if (!confirmed) return;
      await api.delete(`/boards/${boardId}/members/${userId}`);
      // Leaving a board that is only readable by others ends in the read-only view of it.
      if (isSelf && view.board.visibility === "members") navigate("/");
      else await reload();
    });

  const addTeam = (teamId: string, role: MemberRole) =>
    attempt(async () => {
      await api.post(`/boards/${boardId}/teams`, { team_id: teamId, role });
      await reload();
    });

  const changeTeamRole = (teamId: string, role: string) =>
    attempt(async () => {
      await api.patch(`/boards/${boardId}/teams/${teamId}`, { role });
      await reload();
    });

  const removeTeam = (team: BoardTeam) =>
    attempt(async () => {
      const confirmed = await confirm({
        title: "Remove team?",
        message: `The people of ${team.name} lose their access to the board unless they have it another way.`,
        confirmLabel: "Remove team",
        danger: true,
      });
      if (!confirmed) return;
      await api.delete(`/boards/${boardId}/teams/${team.team_id}`);
      await reload();
    });

  const archiveBoard = () =>
    attempt(async () => {
      const confirmed = await confirm({
        title: "Archive board?",
        message: "It disappears from your boards.",
        confirmLabel: "Archive board",
      });
      if (!confirmed) return;
      await api.patch(`/boards/${boardId}`, { archived: true });
      navigate("/");
    });

  const deleteBoard = () =>
    attempt(async () => {
      const confirmed = await confirm({
        title: "Delete board?",
        message: "This deletes the board with all its lists and cards for good.",
        confirmLabel: "Delete board",
        danger: true,
        requireText: view.board.title,
      });
      if (!confirmed) return;
      await api.delete(`/boards/${boardId}`);
      navigate("/");
    });

  const ownerTeam = view.teams.find((team) => team.source === "owner");
  const ownerPerson = view.members.find((member) => member.source === "owner");
  const addableTeams = myTeams.filter((team) => !view.teams.some((onBoard) => onBoard.team_id === team.id));

  return (
    <Dialog title="Board settings" onClose={onClose} className="settings-dialog">
      <DialogHeader title="Board settings" onClose={onClose} />
      <div className="dialog-body stack">
        {canEdit && (
          <Section title="Background">
            <BackgroundPicker
              value={view.board.background}
              onChange={(background) => void changeBackground(background)}
              photos={photos}
              onRemovePhoto={(photo) => void removePhoto(photo)}
            />
            <div className="row photo-upload">
              <button className="button" onClick={() => photoInput.current?.click()}>
                Upload photo
              </button>
              <input
                ref={photoInput}
                type="file"
                accept="image/png,image/jpeg,image/gif,image/webp"
                hidden
                aria-label="Upload background photo"
                onChange={(event) => {
                  const file = event.target.files?.[0];
                  event.target.value = "";
                  if (file) void uploadPhoto(file);
                }}
              />
            </div>
          </Section>
        )}

        <Section title="Owner and visibility">
          <p>
            Owner:{" "}
            <strong>
              {ownerTeam ? <Link to={`/t/${ownerTeam.team_id}`}>{ownerTeam.name}</Link> : ownerPerson?.name}
            </strong>
            {ownerTeam && <span className="hint"> (its owners and admins are the owner, its other members edit)</span>}
          </p>
          <label>
            Visibility
            <select
              value={view.board.visibility}
              disabled={!isOwner}
              aria-describedby={isOwner ? undefined : "owner-only-note"}
              onChange={(e) => void changeVisibility(e.target.value as Visibility)}
            >
              {VISIBILITIES.map((option) => (
                <option key={option} value={option}>
                  {VISIBILITY_LABELS[option]}
                </option>
              ))}
            </select>
          </label>
          <div className="row">
            <button className="button" disabled={!isOwner} aria-describedby={isOwner ? undefined : "owner-only-note"} onClick={() => setIsTransferOpen(true)}>
              Transfer ownership…
            </button>
          </div>
          {!isOwner && (
            <p id="owner-only-note" className="hint">
              {OWNER_ONLY_NOTE}
            </p>
          )}
          {isTransferOpen && (
            <TransferBoardDialog boardId={boardId} boardTitle={view.board.title} onClose={() => setIsTransferOpen(false)} onTransferred={() => void reload()} />
          )}
        </Section>

        <Section sectionRef={peopleSection} title={`People (${view.members.length})`}>
          <ul className="member-list">
            {view.members.map((member) => (
              <li key={member.user_id} className="member-row">
                <Avatar name={member.name} color={member.avatar_color} url={member.avatar_url} size="sm" />
                <span className="member-name">
                  {member.name}
                  {member.user_id === user?.id && " (you)"}
                  {member.source === "team" && <span className="hint"> via team</span>}
                  {member.source === "board" && member.explicit_role !== member.role && <span className="hint"> {member.role} via team</span>}
                </span>
                {canEdit && member.source === "board" ? (
                  <select aria-label={`Role of ${member.name}`} value={member.explicit_role ?? member.role} onChange={(e) => void changeRole(member.user_id, e.target.value)}>
                    {ROLES.map((role) => (
                      <option key={role} value={role}>
                        {role}
                      </option>
                    ))}
                  </select>
                ) : (
                  <span className="role-badge">{member.role}</span>
                )}
                {member.source === "board" && (canEdit || member.user_id === user?.id) && (
                  <button className="button" onClick={() => void removeMember(member.user_id)}>
                    {member.user_id === user?.id ? "Leave" : "Remove"}
                  </button>
                )}
              </li>
            ))}
          </ul>
          {canEdit && <AddPerson excludedUserIds={view.members.map((member) => member.user_id)} onAdd={(userId, role) => void addMember(userId, role)} />}
        </Section>

        <Section title={`Teams (${view.teams.length})`}>
          {view.teams.length === 0 && <p className="hint">No team is on this board.</p>}
          <ul className="member-list">
            {view.teams.map((team) => (
              <li key={team.team_id} className="member-row">
                <span className="member-name">
                  <Link to={`/t/${team.team_id}`}>{team.name}</Link>
                  {team.source === "owner" && <span className="hint"> owns the board</span>}
                </span>
                {canEdit && team.source === "board" ? (
                  <select aria-label={`Role of the team ${team.name}`} value={team.role} onChange={(e) => void changeTeamRole(team.team_id, e.target.value)}>
                    {ROLES.map((role) => (
                      <option key={role} value={role}>
                        {role}
                      </option>
                    ))}
                  </select>
                ) : (
                  <span className="role-badge">{team.source === "owner" ? "owner team" : team.role}</span>
                )}
                {canEdit && team.source === "board" && (
                  <button className="button" onClick={() => void removeTeam(team)}>
                    Remove
                  </button>
                )}
              </li>
            ))}
          </ul>
          {canEdit && addableTeams.length > 0 && <AddTeam teams={addableTeams} onAdd={(teamId, role) => void addTeam(teamId, role)} />}
        </Section>

        <Section title="Labels">
          <LabelList />
        </Section>

        {canEdit && (
          <Section title="Link types of this board">
            <p className="hint">Only cards of this board can be linked with these. The global types are set by instance admins.</p>
            <LinkTypeEditor boardId={boardId} />
          </Section>
        )}

        {view.my_role !== "reader" && <ArchivedSection />}

        {view.my_role !== "reader" && (
          <Section title="Danger zone">
            <div className="row">
              <button className="button" disabled={!canEdit} aria-describedby={canEdit ? undefined : "owner-only-delete-note"} onClick={() => void archiveBoard()}>
                Archive board
              </button>
              <button className="button danger" disabled={!isOwner} aria-describedby={isOwner ? undefined : "owner-only-delete-note"} onClick={() => void deleteBoard()}>
                Delete board
              </button>
            </div>
            {!isOwner && (
              <p id="owner-only-delete-note" className="hint">
                {canEdit ? OWNER_ONLY_NOTE : "Only editors can archive the board and only the board owner can delete it"}
              </p>
            )}
          </Section>
        )}
      </div>
    </Dialog>
  );
}

/** Search for a person and the role to add them with. */
function AddPerson({ excludedUserIds, onAdd }: { excludedUserIds: string[]; onAdd: (userId: string, role: MemberRole) => void }) {
  const [role, setRole] = useState<MemberRole>("editor");
  return (
    <div className="add-member">
      <label>
        Add as
        <select value={role} onChange={(e) => setRole(e.target.value as MemberRole)}>
          {ROLES.map((option) => (
            <option key={option} value={option}>
              {option}
            </option>
          ))}
        </select>
      </label>
      <UserSearch excludedUserIds={excludedUserIds} onPick={(picked) => onAdd(picked.id, role)} />
    </div>
  );
}

/** Picks one of the user's teams and the role its people get. */
function AddTeam({ teams, onAdd }: { teams: Team[]; onAdd: (teamId: string, role: MemberRole) => void }) {
  const [teamId, setTeamId] = useState("");
  const [role, setRole] = useState<MemberRole>("editor");
  return (
    <div className="row add-member">
      <select aria-label="Team to add" value={teamId} onChange={(e) => setTeamId(e.target.value)}>
        <option value="">Add one of your teams…</option>
        {teams.map((team) => (
          <option key={team.id} value={team.id}>
            {team.name}
          </option>
        ))}
      </select>
      <select aria-label="Role of the team" value={role} onChange={(e) => setRole(e.target.value as MemberRole)}>
        {ROLES.map((option) => (
          <option key={option} value={option}>
            {option}
          </option>
        ))}
      </select>
      <button
        className="button"
        disabled={!teamId}
        onClick={() => {
          onAdd(teamId, role);
          setTeamId("");
        }}
      >
        Add team
      </button>
    </div>
  );
}

function ArchivedSection() {
  const { view, canEdit, setView } = useBoard();
  const attempt = useAttempt();
  const confirm = useConfirm();
  const [archived, setArchived] = useState<ArchivedItems | null>(null);

  useEffect(() => {
    api.get<ArchivedItems>(`/boards/${view.board.id}/archived`).then(setArchived);
  }, [view.board.id]);

  const restoreList = (listId: string) =>
    attempt(async () => {
      const restored = await api.patch<ArchivedItems["lists"][number]>(`/lists/${listId}`, { archived: false });
      setArchived((current) => current && { ...current, lists: current.lists.filter((list) => list.id !== listId) });
      setView((current) => ({ ...current, lists: [...current.lists, restored] }));
    });

  const deleteList = (list: ArchivedItems["lists"][number]) =>
    attempt(async () => {
      const confirmed = await confirm({
        title: "Delete list?",
        message: `This deletes the list "${list.title}" and all its cards for good.`,
        confirmLabel: "Delete list",
        danger: true,
      });
      if (!confirmed) return;
      await api.delete(`/lists/${list.id}`);
      setArchived((current) => current && { ...current, lists: current.lists.filter((other) => other.id !== list.id), cards: current.cards.filter((card) => card.list_id !== list.id) });
    });

  const restoreCard = (cardId: string) =>
    attempt(async () => {
      const restored = await api.patch<CardDetail>(`/cards/${cardId}`, { archived: false });
      setArchived((current) => current && { ...current, cards: current.cards.filter((card) => card.id !== cardId) });
      setView((current) => ({ ...current, cards: upsertCard(current.cards, toSummary(restored)) }));
    });

  const deleteCard = (cardId: string) =>
    attempt(async () => {
      const confirmed = await confirm({
        title: "Delete card?",
        message: "This deletes the card for good.",
        confirmLabel: "Delete card",
        danger: true,
      });
      if (!confirmed) return;
      await api.delete(`/cards/${cardId}`);
      setArchived((current) => current && { ...current, cards: current.cards.filter((card) => card.id !== cardId) });
    });

  return (
    <Section title="Archived items">
      {!archived ? (
        <p className="hint">Loading…</p>
      ) : archived.lists.length + archived.cards.length === 0 ? (
        <p className="hint">Nothing is archived.</p>
      ) : (
        <ul className="archived-list">
          {archived.lists.map((list) => (
            <li key={list.id} className="archived-row">
              <span className="archived-title">
                <span className="role-badge">List</span> {list.title}
              </span>
              {canEdit && (
                <>
                  <button className="button" onClick={() => void restoreList(list.id)}>
                    Restore
                  </button>
                  <button className="button danger" onClick={() => void deleteList(list)}>
                    Delete
                  </button>
                </>
              )}
            </li>
          ))}
          {archived.cards.map((card) => (
            <li key={card.id} className="archived-row">
              <span className="archived-title">
                <span className="role-badge">Card</span> {card.title}
              </span>
              {canEdit && (
                <>
                  <button className="button" onClick={() => void restoreCard(card.id)}>
                    Restore
                  </button>
                  {card.archived && (
                    <button className="button danger" onClick={() => void deleteCard(card.id)}>
                      Delete
                    </button>
                  )}
                </>
              )}
            </li>
          ))}
        </ul>
      )}
    </Section>
  );
}
