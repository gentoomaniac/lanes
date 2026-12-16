import { useEffect, useState } from "react";
import { api, errorMessage } from "../api";
import { BrowserNotificationSettings } from "../browserNotifications/BrowserNotificationSettings";
import { SETTINGS_CHANNEL } from "../browserNotifications/support";
import { FormError } from "../components/FormError";
import { useAction } from "../useAction";
import type { NotificationSettings } from "./types";

const WATCH_OPTIONS: { key: keyof NotificationSettings; label: string }[] = [
  { key: "watch_created_boards", label: "Watch boards I create" },
  { key: "watch_created_cards", label: "Watch cards I create" },
  { key: "watch_cards_added_to", label: "Watch cards I am added to" },
];

/** The notification switches of the profile dialog; each change is saved at once. */
export function NotificationSettingsSection() {
  const [settings, setSettings] = useState<NotificationSettings | null>(null);
  const { run, error, setError } = useAction();

  useEffect(() => {
    api.get<NotificationSettings>("/me/notification-settings").then(setSettings, (e) => setError(errorMessage(e)));
  }, [setError]);

  const change = (key: keyof NotificationSettings, value: boolean) =>
    run(async () => {
      const saved = await api.patch<NotificationSettings>("/me/notification-settings", { [key]: value });
      setSettings(saved);
      // The tab that shows the desktop notifications may be another one.
      if (typeof BroadcastChannel !== "undefined") {
        const channel = new BroadcastChannel(SETTINGS_CHANNEL);
        channel.postMessage(saved);
        channel.close();
      }
    });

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
        <FormError message={error} />
      </div>
    </fieldset>
  );
}
