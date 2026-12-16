import { useEffect, useState } from "react";
import { api, errorMessage } from "../api";
import { BrowserNotificationSettings } from "../browserNotifications/BrowserNotificationSettings";
import { SETTINGS_CHANNEL } from "../browserNotifications/support";
import type { NotificationSettings } from "./types";

const WATCH_OPTIONS: { key: keyof NotificationSettings; label: string }[] = [
  { key: "watch_created_boards", label: "Watch boards I create" },
  { key: "watch_created_cards", label: "Watch cards I create" },
  { key: "watch_cards_added_to", label: "Watch cards I am added to" },
];

/** The notification switches of the profile dialog; each change is saved at once. */
export function NotificationSettingsSection() {
  const [settings, setSettings] = useState<NotificationSettings | null>(null);
  const [error, setError] = useState("");

  useEffect(() => {
    api.get<NotificationSettings>("/me/notification-settings").then(setSettings, (e) => setError(errorMessage(e)));
  }, []);

  const change = async (key: keyof NotificationSettings, value: boolean) => {
    setError("");
    try {
      const saved = await api.patch<NotificationSettings>("/me/notification-settings", { [key]: value });
      setSettings(saved);
      // The tab that shows the desktop notifications may be another one.
      if (typeof BroadcastChannel !== "undefined") {
        const channel = new BroadcastChannel(SETTINGS_CHANNEL);
        channel.postMessage(saved);
        channel.close();
      }
    } catch (e) {
      setError(errorMessage(e));
    }
  };

  return (
    <fieldset id="notification-settings">
      <legend>Notifications</legend>
      <div className="stack">
        {WATCH_OPTIONS.map(({ key, label }) => (
          <label key={key} className="picker-row">
            <input type="checkbox" checked={settings?.[key] ?? false} disabled={!settings} onChange={(event) => void change(key, event.target.checked)} /> {label}
          </label>
        ))}
        <BrowserNotificationSettings settings={settings} change={change} />
        {error && <p className="form-error">{error}</p>}
      </div>
    </fieldset>
  );
}
