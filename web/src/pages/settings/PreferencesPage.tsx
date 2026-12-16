import { useState } from "react";
import { FormError } from "../../components/FormError";
import { NotificationSettingsSection } from "../../notifications/NotificationSettingsSection";
import { isOfflineSavingOn, setOfflineSaving, syncWorker } from "../../offlineSaving";
import { useSession } from "../../session";
import { parseTheme, DEFAULT_THEME } from "../../theme/engine";
import { ThemeSection } from "../../theme/ThemeSection";
import type { Theme } from "../../types";
import { useProfilePatch } from "./useProfilePatch";

const THEMES: { value: Theme; label: string }[] = [
  { value: "system", label: "Match system" },
  { value: "light", label: "Light" },
  { value: "dark", label: "Dark" },
];

/** Appearance, offline reading and notifications: how the app behaves for this user. */
export function PreferencesPage() {
  const { user, instanceColorTheme } = useSession();
  const { patchProfile, error, setError } = useProfilePatch();
  const [isSavingOffline, setIsSavingOffline] = useState(isOfflineSavingOn);
  if (!user) return null;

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

      <ThemeSection user={user} instanceTheme={parseTheme(instanceColorTheme) ?? DEFAULT_THEME} save={(colorTheme) => patchProfile({ color_theme: colorTheme })} />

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

      <NotificationSettingsSection />

      <FormError message={error} />
    </div>
  );
}
