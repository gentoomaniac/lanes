import type { Team } from "../../types.ts";

export interface SettingsItem {
  path: string;
  label: string;
}

export interface SettingsSection {
  id: string;
  title: string;
  items: SettingsItem[];
}

export const PROFILE_PATH = "/settings/profile";
export const PREFERENCES_PATH = "/settings/preferences";
export const NOTIFICATIONS_PATH = "/settings/notifications";

/** The pages of one team; the team page's old address /t/<id> leads to the first. */
export const teamPath = (teamId: string, page: "boards" | "members" | "settings" = "boards") => `/settings/teams/${teamId}/${page}`;

/** The sidebar: the personal pages, one group per team, and for instance admins the server settings. */
export function settingsSections(teams: Team[], isAdmin: boolean): SettingsSection[] {
  const sections: SettingsSection[] = [
    {
      id: "personal",
      title: "Personal settings",
      items: [
        { path: PROFILE_PATH, label: "Profile" },
        { path: "/settings/activity", label: "Activity" },
        { path: NOTIFICATIONS_PATH, label: "Notifications" },
        { path: PREFERENCES_PATH, label: "Settings" },
        { path: "/settings/applications", label: "Applications" },
      ],
    },
    ...teams.map((team) => ({
      id: `team-${team.id}`,
      title: team.name,
      items: [
        { path: teamPath(team.id), label: "Boards" },
        { path: teamPath(team.id, "members"), label: "Members" },
        { path: teamPath(team.id, "settings"), label: "Settings" },
      ],
    })),
  ];
  if (isAdmin) sections.push({ id: "admin", title: "Administration", items: [{ path: "/admin", label: "Server settings" }] });
  return sections;
}

/** The item whose page the address shows, if any. */
export function currentSettingsItem(sections: SettingsSection[], pathname: string): (SettingsItem & { section: string }) | undefined {
  for (const section of sections) {
    const item = section.items.find((candidate) => candidate.path === pathname);
    if (item) return { ...item, section: section.title };
  }
  return undefined;
}
