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

export const ADMIN_PATH = "/admin";
export const PROFILE_PATH = "/settings/profile";
export const PREFERENCES_PATH = "/settings/preferences";
export const NOTIFICATIONS_PATH = "/settings/notifications";

/** The pages of one team; the team page's old address /t/<id> leads to the first. */
export const teamPath = (teamId: string, page: "boards" | "members" | "settings" = "boards") => `/settings/teams/${teamId}/${page}`;

export const boardPath = (boardId: string) => `/b/${boardId}`;

/** The pages of one board's settings; without a section the first one the user may see opens. */
export const boardSettingsPath = (boardId: string, section = "") => `${boardPath(boardId)}/settings${section && `/${section}`}`;

/** The sidebar: the personal pages, one group per team, and for instance admins the server settings. */
export function settingsSections(teams: Team[], isAdmin: boolean): SettingsSection[] {
  const sections: SettingsSection[] = [
    {
      id: "personal",
      title: "Personal settings",
      items: [
        { path: PROFILE_PATH, label: "Profile" },
        { path: "/settings/security", label: "Security" },
        { path: "/settings/storage", label: "Storage" },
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
  if (isAdmin) sections.push({ id: "admin", title: "Administration", items: [{ path: ADMIN_PATH, label: "Server settings" }] });
  return sections;
}

/** The pages of the server settings; /admin leads to the first. */
export const ADMIN_PAGES = [
  { slug: "overview", label: "Overview" },
  { slug: "general", label: "General" },
  { slug: "email", label: "Email" },
  { slug: "sso", label: "Single sign-on" },
  { slug: "users", label: "Users" },
  { slug: "boards", label: "Boards" },
  { slug: "link-types", label: "Link types" },
  { slug: "audit-log", label: "Audit log" },
] as const;

export function adminSections(): SettingsSection[] {
  return [{ id: "server", title: "Server settings", items: ADMIN_PAGES.map(({ slug, label }) => ({ path: `${ADMIN_PATH}/${slug}`, label })) }];
}

/** The item whose page the address shows, if any. */
export function currentSettingsItem(sections: SettingsSection[], pathname: string): (SettingsItem & { section: string }) | undefined {
  for (const section of sections) {
    const item = section.items.find((candidate) => candidate.path === pathname);
    if (item) return { ...item, section: section.title };
  }
  return undefined;
}
