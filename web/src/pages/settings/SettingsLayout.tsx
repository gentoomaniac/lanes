import { createContext, useContext, useMemo } from "react";
import { Outlet } from "react-router";
import { useSession } from "../../session";
import type { Team } from "../../types";
import { useLoad } from "../../useLoad";
import { settingsReturnPath } from "./returnPath";
import { settingsSections } from "./sections";
import { SettingsShell } from "./SettingsShell";

const TeamsContext = createContext<{ teams: Team[]; reloadTeams: () => Promise<void> }>({ teams: [], reloadTeams: async () => {} });

/** The teams of the sidebar, and a way for a page that changes them (rename, leave, delete) to refresh it. */
export function useSettingsTeams() {
  return useContext(TeamsContext);
}

/** The /settings pages: the personal pages and one group per team in the sidebar. The page itself is the outlet. */
export function SettingsLayout() {
  const { user } = useSession();
  const { data: teams, reload: reloadTeams } = useLoad<Team[]>("/teams", []);
  const teamsContext = useMemo(() => ({ teams, reloadTeams }), [teams, reloadTeams]);

  if (!user) return null;
  return (
    <SettingsShell sections={settingsSections(teams, user.is_admin)} closeTo={settingsReturnPath()} closeLabel="Close settings" fallbackTitle="Settings">
      <TeamsContext.Provider value={teamsContext}>
        <Outlet />
      </TeamsContext.Provider>
    </SettingsShell>
  );
}
