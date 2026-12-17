import { useCallback, useEffect, useState } from "react";
import { Navigate, Outlet, useNavigate, useOutletContext, useParams } from "react-router";
import { api, errorMessage } from "../../api";
import { BoardTiles } from "../../components/BoardTiles";
import { FormError } from "../../components/FormError";
import { MemberIdentity } from "../../components/MemberIdentity";
import { useOverviewReload } from "../../board/liveUpdates";
import { BotsSection } from "../../components/BotsSection";
import { useConfirm } from "../../components/Confirm";
import { CreateBoardDialog } from "../../components/CreateBoardDialog";
import { InlineEdit } from "../../components/InlineEdit";
import { InviteLinks } from "../../components/InviteLinks";
import { UserSearch } from "../../components/UserSearch";
import { useRegistrationInfo } from "../../registration";
import { useSession } from "../../session";
import type { Board, BoardGroups, Team, TeamMember, TeamRole } from "../../types";
import { useAction } from "../../useAction";
import { teamPath } from "./sections";
import { useSettingsTeams } from "./SettingsLayout";
import "./team.css";

const ROLES: TeamRole[] = ["owner", "admin", "member"];

/** Owners manage everyone; admins manage everyone but owners. */
function canManageMember(myRole: TeamRole, member: TeamMember): boolean {
  return myRole === "owner" || (myRole === "admin" && member.role !== "owner");
}

/** What the pages of one team share, from TeamLayout. */
interface TeamContext {
  team: Team;
  /** Runs a team change; the API answers with the whole team. */
  change: (action: Promise<Team | void>) => Promise<boolean>;
  setError: (message: string) => void;
}

const useTeam = () => useOutletContext<TeamContext>();

/** The old address of a team's page. */
export function TeamRedirect() {
  const { teamId } = useParams();
  return <Navigate to={teamPath(teamId ?? "")} replace />;
}

/** Loads the team of the address and shows its name above the page (Boards, Members or Settings). */
export function TeamLayout() {
  const { teamId } = useParams();
  const { reloadTeams } = useSettingsTeams();
  const [team, setTeam] = useState<Team | null>(null);
  const { run, error, setError } = useAction();

  useEffect(() => {
    // A fast switch to another team must not end with the answer for the old one.
    let isCurrent = true;
    setTeam(null);
    setError("");
    api.get<Team>(`/teams/${teamId}`).then(
      (loaded) => isCurrent && setTeam(loaded),
      (e) => isCurrent && setError(errorMessage(e)),
    );
    return () => {
      isCurrent = false;
    };
  }, [teamId, setError]);

  const change = (action: Promise<Team | void>) =>
    run(async () => {
      const updated = await action;
      if (updated) {
        setTeam(updated);
        reloadTeams();
      }
    });

  if (!team) return error ? <p className="form-error">{error}</p> : <p className="hint">Loading…</p>;
  const context: TeamContext = { team, change, setError };
  return (
    <div className="stack">
      <h1>{team.name}</h1>
      {team.description && <p className="team-description">{team.description}</p>}
      <FormError message={error} />
      <Outlet context={context} />
    </div>
  );
}

export function TeamBoardsPage() {
  const { team, setError } = useTeam();
  const [boards, setBoards] = useState<Board[]>([]);
  const [isCreateBoardOpen, setIsCreateBoardOpen] = useState(false);

  const loadBoards = useCallback(() => {
    api.get<BoardGroups>("/boards").then(
      (groups) => setBoards(groups.teams.find((entry) => entry.team.id === team.id)?.boards ?? []),
      (e) => setError(errorMessage(e)),
    );
  }, [team.id, setError]);
  useEffect(loadBoards, [loadBoards]);
  useOverviewReload("boards", loadBoards);

  return (
    <section className="home-section">
      <h2>Boards</h2>
      <BoardTiles boards={boards} onChanged={loadBoards} onCreate={() => setIsCreateBoardOpen(true)} />
      {isCreateBoardOpen && <CreateBoardDialog initialTeamId={team.id} onClose={() => setIsCreateBoardOpen(false)} />}
    </section>
  );
}

export function TeamMembersPage() {
  const { team, change, setError } = useTeam();
  const { user } = useSession();
  const { reloadTeams } = useSettingsTeams();
  const navigate = useNavigate();
  const confirm = useConfirm();
  if (!user) return null;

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
      if (isSelf) {
        reloadTeams();
        navigate("/");
      } else {
        await change(api.get<Team>(`/teams/${team.id}`));
      }
    } catch (e) {
      setError(errorMessage(e));
    }
  };

  return (
    <section className="home-section">
      <h2>Members ({members.length})</h2>
      <ul className="member-list">
        {members.map((member) => (
          <li key={member.user_id} className="member-row">
            <MemberIdentity person={member} isSelf={member.user_id === user.id} showEmail nameClassName="member-name" />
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
            {member.via_sso && (
              <span className="role-badge" title="The groups of their sign-in gave this membership">
                via SSO
              </span>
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
  );
}

export function TeamSettingsPage() {
  const { team, change, setError } = useTeam();
  const { reloadTeams } = useSettingsTeams();
  const navigate = useNavigate();
  const confirm = useConfirm();
  const registration = useRegistrationInfo();
  const isAdmin = team.my_role !== "member";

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
      reloadTeams();
      navigate("/");
    } catch (e) {
      setError(errorMessage(e));
    }
  };

  return (
    <>
      <section className="home-section">
        <h2>Name and description</h2>
        <p>
          <InlineEdit label="team name" value={team.name} isReadOnly={!isAdmin} onSave={(name) => void change(api.patch<Team>(`/teams/${team.id}`, { name }))} />
        </p>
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
    </>
  );
}
