import { useState } from "react";
import { Link, useNavigate } from "react-router";
import { api } from "../../api";
import { useConfirm } from "../../components/Confirm";
import { MemberIdentity } from "../../components/MemberIdentity";
import { UserSearch } from "../../components/UserSearch";
import { teamPath } from "../../pages/settings/sections";
import { useSession } from "../../session";
import type { BoardTeam, MemberRole, Team, User } from "../../types";
import { useLoad } from "../../useLoad";
import { useAttempt, useBoard } from "../BoardContext";
import { SettingsSection } from "./SettingsSection";

const ROLES: MemberRole[] = ["editor", "viewer"];
const DEFAULT_ROLE: MemberRole = "viewer";

/** The people on the board, with their roles. */
export function PeopleSection() {
  const { view, canEdit, reload } = useBoard();
  const { user } = useSession();
  const attempt = useAttempt();
  const confirm = useConfirm();
  const navigate = useNavigate();
  const boardId = view.board.id;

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

  return (
    <SettingsSection title={`People (${view.members.length})`}>
      <ul className="member-list">
        {view.members.map((member) => (
          <li key={member.user_id} className="member-row">
            <MemberIdentity person={member} avatarSize="sm" isSelf={member.user_id === user?.id} nameClassName="member-name">
              {member.source === "team" && <span className="hint"> via team</span>}
              {member.source === "board" && member.explicit_role !== member.role && <span className="hint"> {member.role} via team</span>}
            </MemberIdentity>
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
    </SettingsSection>
  );
}

/** The teams on the board, with their roles, and for editors a picker to add one of their own teams. */
export function TeamsSection() {
  const { view, canEdit, reload } = useBoard();
  const attempt = useAttempt();
  const confirm = useConfirm();
  const boardId = view.board.id;
  const { data: myTeams } = useLoad<Team[]>(canEdit ? "/teams" : null, []);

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

  const addableTeams = myTeams.filter((team) => !view.teams.some((onBoard) => onBoard.team_id === team.id));

  return (
    <SettingsSection title={`Teams (${view.teams.length})`}>
      {view.teams.length === 0 && <p className="hint">No team is on this board.</p>}
      <ul className="member-list">
        {view.teams.map((team) => (
          <li key={team.team_id} className="member-row">
            <span className="member-name">
              <Link to={teamPath(team.team_id)}>{team.name}</Link>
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
    </SettingsSection>
  );
}

/** Search for a person first, then choose the role to add them with (viewer unless changed). */
function AddPerson({ excludedUserIds, onAdd }: { excludedUserIds: string[]; onAdd: (userId: string, role: MemberRole) => void }) {
  const [picked, setPicked] = useState<User | null>(null);
  const [role, setRole] = useState<MemberRole>(DEFAULT_ROLE);

  if (!picked) {
    return (
      <div className="add-member">
        <UserSearch excludedUserIds={excludedUserIds} onPick={setPicked} />
      </div>
    );
  }
  return (
    <form
      className="row add-member"
      onSubmit={(event) => {
        event.preventDefault();
        onAdd(picked.id, role);
        setPicked(null);
        setRole(DEFAULT_ROLE);
      }}
    >
      <MemberIdentity person={picked} avatarSize="sm" />
      <select autoFocus aria-label="Role to add as" value={role} onChange={(e) => setRole(e.target.value as MemberRole)}>
        {ROLES.map((option) => (
          <option key={option} value={option}>
            {option}
          </option>
        ))}
      </select>
      <button type="submit" className="button primary">
        Add
      </button>
      <button type="button" className="button" onClick={() => setPicked(null)}>
        Cancel
      </button>
    </form>
  );
}

/** Picks one of the user's teams and the role its people get. */
function AddTeam({ teams, onAdd }: { teams: Team[]; onAdd: (teamId: string, role: MemberRole) => void }) {
  const [teamId, setTeamId] = useState("");
  const [role, setRole] = useState<MemberRole>(DEFAULT_ROLE);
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
