import { useState, type ReactNode } from "react";
import { Link, useLocation } from "react-router";
import { ArchivedBoards } from "../components/ArchivedBoards";
import { BoardTiles } from "../components/BoardTiles";
import { CreateBoardDialog } from "../components/CreateBoardDialog";
import { Icon } from "../components/Icon";
import { useOverviewReload } from "../board/liveUpdates";
import type { ArchivedBoard, BoardGroups } from "../types";
import { useLoad } from "../useLoad";
import { teamPath } from "./settings/sections";
import "./home.css";

function Section({ title, children }: { title: ReactNode; children: ReactNode }) {
  return (
    <section className="home-section">
      <h2>{title}</h2>
      {children}
    </section>
  );
}

export function HomePage() {
  /** Why the user was sent here, e.g. the board they were on was deleted. */
  const notice = (useLocation().state as { notice?: string } | null)?.notice;
  const { data: groups, error, reload: load } = useLoad<BoardGroups>("/boards");
  const [isArchiveShown, setIsArchiveShown] = useState(false);
  const archive = useLoad<ArchivedBoard[]>(isArchiveShown ? "/boards/archived" : null);
  const reloadArchive = archive.reload;
  useOverviewReload("boards", () => {
    void load();
    void reloadArchive();
  });
  /** Set while the create dialog is open: the preselected team, null for personal. */
  const [createForTeam, setCreateForTeam] = useState<{ id: string | null } | null>(null);

  if (error) return <p className="page-message form-error">{error}</p>;
  if (!groups) return <p className="page-message">Loading…</p>;
  const teamNames = new Map(groups.teams.map(({ team }) => [team.id, team.name]));

  return (
    <main className="page">
      {notice && <p className="home-notice">{notice}</p>}
      {groups.starred.length > 0 && (
        <Section title="★ Starred boards">
          <BoardTiles boards={groups.starred} onChanged={load} teamNames={teamNames} />
        </Section>
      )}
      {groups.recent.length > 0 && (
        <Section
          title={
            <>
              <Icon name="clock" size={20} /> Recently viewed
            </>
          }
        >
          <BoardTiles boards={groups.recent} onChanged={load} teamNames={teamNames} areMemberBoards={false} />
        </Section>
      )}
      <Section title="Personal boards">
        <BoardTiles boards={groups.personal} onChanged={load} onCreate={() => setCreateForTeam({ id: null })} />
      </Section>
      {groups.shared.length > 0 && (
        <Section title="Shared with me">
          <BoardTiles boards={groups.shared} onChanged={load} />
        </Section>
      )}
      {groups.templates.length > 0 && (
        <Section title="Templates">
          <BoardTiles boards={groups.templates} onChanged={load} teamNames={teamNames} />
        </Section>
      )}
      {groups.teams.map(({ team, boards }) => (
        <Section key={team.id} title={<Link to={teamPath(team.id)}>{team.name}</Link>}>
          <BoardTiles boards={boards} onChanged={load} onCreate={() => setCreateForTeam({ id: team.id })} />
        </Section>
      ))}
      <Section title="Archived boards">
        {isArchiveShown ? (
          <ArchivedBoards archive={archive} onRestored={load} />
        ) : (
          <button className="button" onClick={() => setIsArchiveShown(true)}>
            Show archived boards
          </button>
        )}
      </Section>
      {createForTeam && <CreateBoardDialog initialTeamId={createForTeam.id} onClose={() => setCreateForTeam(null)} />}
    </main>
  );
}
