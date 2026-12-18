import { useState } from "react";
import { FormError } from "../../components/FormError";
import { NotificationSettingsSection } from "../../notifications/NotificationSettingsSection";
import { isOfflineSavingOn, setOfflineSaving, syncWorker } from "../../offlineSaving";
import { useSession } from "../../session";
import { parseTheme, DEFAULT_THEME } from "../../theme/engine";
import { ThemeSection, themeName } from "../../theme/ThemeSection";
import type { Theme } from "../../types";
import { useProfilePatch } from "./useProfilePatch";

const THEMES: { value: Theme; label: string }[] = [
  { value: "system", label: "Match system" },
  { value: "light", label: "Light" },
  { value: "dark", label: "Dark" },
];

/** Appearance, offline reading, link previews and notifications: how the app behaves for this user. */
export function PreferencesPage() {
  const { user, instanceColorTheme } = useSession();
  const { patchProfile, error, setError } = useProfilePatch();
  const [isSavingOffline, setIsSavingOffline] = useState(isOfflineSavingOn);
  if (!user) return null;
  const own = parseTheme(user.color_theme);
  const instanceTheme = parseTheme(instanceColorTheme) ?? DEFAULT_THEME;

  const chooseOfflineSaving = (isOn: boolean) => {
    setError(setOfflineSaving(isOn) ? "" : "This device would not store the choice; it holds until the page is closed.");
    setIsSavingOffline(isOn);
    void syncWorker(user.id);
  };

  return (
    <div className="stack">
      <h1>Settings</h1>
      <fieldset>
        <legend>Appearance</legend>
        <div className="segmented">
          {THEMES.map(({ value, label }) => (
            <button key={value} className={user.theme === value ? "selected" : ""} onClick={() => patchProfile({ theme: value })}>
              {label}
            </button>
          ))}
        </div>
      </fieldset>

      <ThemeSection
        user={user}
        legend="Colour theme"
        summary={own ? `Your theme: ${themeName(own)}.` : `You use the instance's theme: ${themeName(instanceTheme)}.`}
        value={user.color_theme}
        fallback={instanceTheme}
        resetLabel="Reset to the instance theme"
        save={(colorTheme) => patchProfile({ color_theme: colorTheme })}
      />

      <fieldset>
        <legend>Boards</legend>
        <label className="picker-row">
          <input type="checkbox" checked={user.use_board_themes} onChange={(e) => void patchProfile({ use_board_themes: e.target.checked })} />
          Use board themes
        </label>
        <p className="hint">A board can have a colour theme of its own. Turn this off to keep your own theme on every board.</p>
        <label className="picker-row">
          <input type="checkbox" checked={user.show_board_backgrounds} onChange={(e) => void patchProfile({ show_board_backgrounds: e.target.checked })} />
          Show board backgrounds
        </label>
        <p className="hint">Turn this off to see the plain page colour instead of the colours and photos of boards.</p>
      </fieldset>

      <fieldset>
        <legend>Cards table</legend>
        <label className="picker-row">
          <input type="radio" name="cards-table" checked={user.cards_table === "standard"} onChange={() => void patchProfile({ cards_table: "standard" })} />
          Standard
        </label>
        <p className="hint">Roomy rows: the title with its reference and checklist below, the board with its owner. On phones two short lines per card.</p>
        <label className="picker-row">
          <input type="radio" name="cards-table" checked={user.cards_table === "compact"} onChange={() => void patchProfile({ cards_table: "compact" })} />
          Compact
        </label>
        <p className="hint">One dense line per card with every column, to see as many cards as possible. On phones the title and the due date.</p>
      </fieldset>

      <fieldset>
        <legend>Offline reading</legend>
        <label className="picker-row">
          <input type="checkbox" checked={isSavingOffline} onChange={(e) => chooseOfflineSaving(e.target.checked)} />
          Keep boards for offline reading on this device
        </label>
        <p className="hint">
          This device saves the boards and cards you open, so that you can read them without a connection, until you log out or after 30 days.
          Anyone who can use this browser profile can read them; leave it off on a shared computer.
        </p>
      </fieldset>

      <fieldset>
        <legend>Link previews</legend>
        <label className="picker-row">
          <input type="checkbox" checked={user.show_link_previews} onChange={(e) => void patchProfile({ show_link_previews: e.target.checked })} />
          Show link previews on cards
        </label>
        <p className="hint">Cards that link to a web page show its picture, title and site. Turn this off to see none of them; your boards and other people are not affected.</p>
      </fieldset>

      <NotificationSettingsSection />

      <FormError message={error} />
    </div>
  );
}
