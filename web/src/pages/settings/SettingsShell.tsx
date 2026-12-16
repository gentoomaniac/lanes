import { useEffect, useRef, useState, type ReactNode } from "react";
import { Link, NavLink, useLocation } from "react-router";
import { Icon } from "../../components/Icon";
import { currentSettingsItem, type SettingsSection } from "./sections";
import "./settings.css";

interface SettingsShellProps {
  /** The sidebar groups. */
  sections: SettingsSection[];
  /** Where the close button leads. */
  closeTo: string;
  closeLabel: string;
  /** The phone menu's label while no sidebar item matches the address. */
  fallbackTitle: string;
  children: ReactNode;
}

/**
 * The frame every settings page shares (personal, team, server and board settings): a close
 * button, a sidebar that turns into a menu on a phone, and the page beside it.
 */
export function SettingsShell({ sections, closeTo, closeLabel, fallbackTitle, children }: SettingsShellProps) {
  const { pathname } = useLocation();
  const [isMenuOpen, setIsMenuOpen] = useState(false);
  const current = currentSettingsItem(sections, pathname);
  const currentTitle = current ? `${current.section}: ${current.label}` : fallbackTitle;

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

  return (
    <div className="settings">
      {/* First in tab order; it sits top right. */}
      <Link className="icon-button settings-close" to={closeTo} title={closeLabel} aria-label={closeLabel}>
        <Icon name="close" size={18} />
      </Link>
      <button ref={menuToggle} className="button settings-menu-toggle" aria-expanded={isMenuOpen} aria-controls="settings-nav" onClick={() => setIsMenuOpen(!isMenuOpen)}>
        <Icon name="more" size={16} /> <span className="settings-menu-label" title={current ? currentTitle : undefined}>{currentTitle}</span>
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
      <main className="settings-page">{children}</main>
    </div>
  );
}
