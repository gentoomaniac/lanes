import { useEffect, useState } from "react";
import { api, errorMessage } from "../api";
import type { NotificationSettings } from "./types";

const OPTIONS: { key: keyof NotificationSettings; label: string }[] = [
  { key: "watch_created_boards", label: "Watch boards I create" },
  { key: "watch_created_cards", label: "Watch cards I create" },
  { key: "watch_cards_added_to", label: "Watch cards I am added to" },
];

/** The automatic watching switches of the profile dialog; each change is saved at once. */
export function NotificationSettingsSection() {
  const [settings, setSettings] = useState<NotificationSettings | null>(null);
  const [error, setError] = useState("");

  useEffect(() => {
    api.get<NotificationSettings>("/me/notification-settings").then(setSettings, (e) => setError(errorMessage(e)));
  }, []);

  const change = async (key: keyof NotificationSettings, value: boolean) => {
    setError("");
    try {
      setSettings(await api.patch<NotificationSettings>("/me/notification-settings", { [key]: value }));
    } catch (e) {
      setError(errorMessage(e));
    }
  };

  return (
    <fieldset id="notification-settings">
      <legend>Notifications</legend>
      <div className="stack">
        {OPTIONS.map(({ key, label }) => (
          <label key={key} className="picker-row">
            <input type="checkbox" checked={settings?.[key] ?? false} disabled={!settings} onChange={(event) => void change(key, event.target.checked)} /> {label}
          </label>
        ))}
        {error && <p className="form-error">{error}</p>}
      </div>
    </fieldset>
  );
}
