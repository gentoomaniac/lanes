import { Outlet, useLocation } from "react-router";
import { useSession } from "../session";
import { settingsReturnPath } from "./settings/returnPath";
import { adminSections, currentSettingsItem } from "./settings/sections";
import { SettingsShell } from "./settings/SettingsShell";
import "./admin.css";

/** The /admin pages, for instance admins: the settings of the whole server, one page per sidebar entry. */
export function AdminPage() {
  const { user } = useSession();
  const { pathname } = useLocation();
  if (!user?.is_admin) return <p className="page-message">Only instance admins can open the server settings.</p>;

  const sections = adminSections();
  return (
    <SettingsShell sections={sections} closeTo={settingsReturnPath()} closeLabel="Close server settings" fallbackTitle="Server settings">
      <h1>{currentSettingsItem(sections, pathname)?.label}</h1>
      <Outlet />
    </SettingsShell>
  );
}
