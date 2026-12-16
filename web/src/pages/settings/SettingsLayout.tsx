import { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState } from "react";
import { Link, NavLink, Outlet, useLocation } from "react-router";
import { api } from "../../api";
import { Icon } from "../../components/Icon";
import { useSession } from "../../session";
import type { Team } from "../../types";
import { settingsReturnPath } from "./returnPath";
import { currentSettingsItem, settingsSections } from "./sections";
import "./settings.css";

const TeamsContext = createContext<{ teams: Team[]; reloadTeams: () => void }>({ teams: [], reloadTeams: () => {} });

/** The teams of the sidebar, and a way for a page that changes them (rename, leave, delete) to refresh it. */
export function useSettingsTeams() {
  return useContext(TeamsContext);
}

/**
 * The frame of every /settings page: a sidebar with the personal pages and one group per team,
 * which turns into a menu on a phone. The page itself is the outlet.
 */
export function SettingsLayout() {
  const { user } = useSession();
  const { pathname } = useLocation();
  const [teams, setTeams] = useState<Team[]>([]);
  const [isMenuOpen, setIsMenuOpen] = useState(false);

  const reloadTeams = useCallback(() => {
    api.get<Team[]>("/teams").then(setTeams, () => {});
  }, []);
  useEffect(reloadTeams, [reloadTeams]);
  const teamsContext = useMemo(() => ({ teams, reloadTeams }), [teams, reloadTeams]);

  // Picking a page closes the menu of a phone.
  useEffect(() => setIsMenuOpen(false), [pathname]);

  // Escape closes the open menu and hands focus back to its button.
  const menuToggle = useRef<HTMLButtonElement>(null);
  useEffect(() => {
    if (!isMenuOpen) return;
    const closeOnEscape = (event: KeyboardEvent) => {
      if (event.key !== "Escape" || event.defaultPrevented) return;
      setIsMenuOpen(false);
      menuToggle.current?.focus();
    };
    window.addEventListener("keydown", closeOnEscape);
    return () => window.removeEventListener("keydown", closeOnEscape);
  }, [isMenuOpen]);

  if (!user) return null;
  const sections = settingsSections(teams, user.is_admin);
  const current = currentSettingsItem(sections, pathname);

  return (
    <div className="settings">
      {/* First in tab order; it sits top right. */}
      <Link className="icon-button settings-close" to={settingsReturnPath()} title="Close settings" aria-label="Close settings">
        <Icon name="close" size={18} />
      </Link>
      <button ref={menuToggle} className="button settings-menu-toggle" aria-expanded={isMenuOpen} aria-controls="settings-nav" onClick={() => setIsMenuOpen(!isMenuOpen)}>
        <Icon name="more" size={16} /> <span className="settings-menu-label" title={current ? `${current.section}: ${current.label}` : undefined}>{current ? `${current.section}: ${current.label}` : "Settings"}</span>
      </button>
      <nav id="settings-nav" className={`settings-nav ${isMenuOpen ? "open" : ""}`} aria-label="Settings">
        {sections.map((section) => (
          <section key={section.id} aria-labelledby={`settings-section-${section.id}`}>
            <h2 id={`settings-section-${section.id}`}>{section.title}</h2>
            <ul>
              {section.items.map((item) => (
                <li key={item.path}>
                  <NavLink to={item.path}>{item.label}</NavLink>
                </li>
              ))}
            </ul>
          </section>
        ))}
      </nav>
      <main className="settings-page">
        <TeamsContext.Provider value={teamsContext}>
          <Outlet />
        </TeamsContext.Provider>
      </main>
    </div>
  );
}
