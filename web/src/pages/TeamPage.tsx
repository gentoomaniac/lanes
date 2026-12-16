import { useCallback, useEffect, useState } from "react";
import { BotBadge } from "../components/BotBadge";
import { useNavigate, useParams } from "react-router";
import { api, errorMessage } from "../api";
import { Avatar } from "../components/Avatar";
import { BoardTiles } from "../components/BoardTiles";
import { useConfirm } from "../components/Confirm";
import { CreateBoardDialog } from "../components/CreateBoardDialog";
import { InlineEdit } from "../components/InlineEdit";
import { InviteLinks } from "../components/InviteLinks";
import { BotsSection } from "../components/BotsSection";
import { UserSearch } from "../components/UserSearch";
import { useRegistrationInfo } from "../registration";
import { useSession } from "../session";
import type { Board, BoardGroups, Team, TeamMember, TeamRole } from "../types";
import "./team.css";

const ROLES: TeamRole[] = ["owner", "admin", "member"];

/** Owners manage everyone; admins manage everyone but owners. */
function canManageMember(myRole: TeamRole, member: TeamMember): boolean {
  return myRole === "owner" || (myRole === "admin" && member.role !== "owner");
}

export function TeamPage() {
  const { teamId } = useParams();
  const navigate = useNavigate();
  const { user } = useSession();
  const confirm = useConfirm();
  const [team, setTeam] = useState<Team | null>(null);
  const [boards, setBoards] = useState<Board[]>([]);
  const [error, setError] = useState("");
  const [isCreateBoardOpen, setIsCreateBoardOpen] = useState(false);
  const registration = useRegistrationInfo();

  const loadBoards = useCallback(() => {
    api.get<BoardGroups>("/boards").then(
      (groups) => setBoards(groups.teams.find((entry) => entry.team.id === teamId)?.boards ?? []),
      (e) => setError(errorMessage(e)),
    );
  }, [teamId]);

  useEffect(() => {
    api.get<Team>(`/teams/${teamId}`).then(setTeam, (e) => setError(errorMessage(e)));
    loadBoards();
  }, [teamId, loadBoards]);

  /** Runs a team change; the API answers with the whole team. */
  const change = async (action: Promise<Team | void>) => {
    setError("");
    try {
      const updated = await action;
      if (updated) setTeam(updated);
    } catch (e) {
      setError(errorMessage(e));
    }
  };

  if (!team || !user) return error ? <p className="page-message form-error">{error}</p> : <p className="page-message">Loading…</p>;

  const isAdmin = team.my_role !== "member";
  const members = team.members ?? [];

  const leaveOrRemove = async (member: TeamMember) => {
    const isSelf = member.user_id === user.id;
    const confirmed = await confirm({
      title: isSelf ? "Leave team?" : "Remove member?",
      message: isSelf ? `You leave ${team.name}.` : `${member.name} is removed from ${team.name}.`,
      confirmLabel: isSelf ? "Leave team" : "Remove member",
      danger: true,
    });
    if (!confirmed) return;
    try {
      await api.delete(`/teams/${team.id}/members/${member.user_id}`);
      if (isSelf) navigate("/");
      else setTeam(await api.get<Team>(`/teams/${team.id}`));
    } catch (e) {
      setError(errorMessage(e));
    }
  };

  const deleteTeam = async () => {
    const confirmed = await confirm({
      title: "Delete team?",
      message: `This deletes ${team.name} and all of its boards for good.`,
      confirmLabel: "Delete team",
      danger: true,
    });
    if (!confirmed) return;
    try {
      await api.delete(`/teams/${team.id}`);
      navigate("/");
    } catch (e) {
      setError(errorMessage(e));
    }
  };

  return (
    <main className="page">
      <h1>
        <InlineEdit label="team name" value={team.name} isReadOnly={!isAdmin} onSave={(name) => void change(api.patch<Team>(`/teams/${team.id}`, { name }))} />
      </h1>
      {(team.description || isAdmin) && (
        <p className="team-description">
          <InlineEdit
            label="description"
            isMultiline
            isEmptyAllowed
            placeholder="Add a description"
            value={team.description}
            isReadOnly={!isAdmin}
            onSave={(description) => void change(api.patch<Team>(`/teams/${team.id}`, { description }))}
          />
        </p>
      )}
      {error && <p className="form-error">{error}</p>}

      <section className="home-section">
        <h2>Boards</h2>
        <BoardTiles boards={boards} onChanged={loadBoards} onCreate={() => setIsCreateBoardOpen(true)} />
      </section>

      <section className="home-section">
        <h2>Members ({members.length})</h2>
        <ul className="member-list">
          {members.map((member) => (
            <li key={member.user_id} className="member-row">
              <Avatar name={member.name} color={member.avatar_color} url={member.avatar_url} />
              <span className="member-name">
                {member.name}
                {member.user_id === user.id && " (you)"}
                {member.is_bot ? <BotBadge owner={member.bot_owner} kind={member.bot_owner_kind} /> : <span className="hint"> {member.email}</span>}
              </span>
              {canManageMember(team.my_role, member) && !member.is_bot ? (
                <select
                  aria-label={`Role of ${member.name}`}
                  value={member.role}
                  onChange={(e) => void change(api.patch<Team>(`/teams/${team.id}/members/${member.user_id}`, { role: e.target.value }))}
                >
                  {ROLES.filter((role) => role !== "owner" || team.my_role === "owner").map((role) => (
                    <option key={role} value={role}>
                      {role}
                    </option>
                  ))}
                </select>
              ) : (
                <span className="role-badge">{member.role}</span>
              )}
              {(canManageMember(team.my_role, member) || member.user_id === user.id) && (
                <button className="button" onClick={() => void leaveOrRemove(member)}>
                  {member.user_id === user.id ? "Leave" : "Remove"}
                </button>
              )}
            </li>
          ))}
        </ul>
        {isAdmin && (
          <div className="add-member">
            <h3>Add a member</h3>
            <UserSearch
              excludedUserIds={members.map((member) => member.user_id)}
              onPick={(picked) => void change(api.post<Team>(`/teams/${team.id}/members`, { user_id: picked.id, role: "member" }))}
            />
          </div>
        )}
      </section>

      {isAdmin && (
        <section className="home-section">
          <h2>Bots</h2>
          <BotsSection teamId={team.id} />
        </section>
      )}

      {isAdmin && registration?.mode === "invite" && (
        <section className="home-section">
          <h2>Invite links</h2>
          <p className="hint">People who register with a link join {team.name}.</p>
          <InviteLinks teamId={team.id} />
        </section>
      )}

      {team.my_role === "owner" && (
        <section className="home-section">
          <button className="button danger" onClick={() => void deleteTeam()}>
            Delete team
          </button>
        </section>
      )}
      {isCreateBoardOpen && <CreateBoardDialog initialTeamId={team.id} onClose={() => setIsCreateBoardOpen(false)} />}
    </main>
  );
}
