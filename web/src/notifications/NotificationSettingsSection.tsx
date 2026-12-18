import { api } from "../api";
import { BrowserNotificationSettings } from "../browserNotifications/BrowserNotificationSettings";
import { SETTINGS_CHANNEL } from "../browserNotifications/support";
import { PushNotificationSettings } from "../push/PushNotificationSettings";
import { DailySummarySettings } from "./DailySummarySettings";
import { MailConfirmation } from "./MailConfirmation";
import { MailCopiesSettings } from "./MailCopiesSettings";
import { FormError } from "../components/FormError";
import { useAction } from "../useAction";
import { useLoad } from "../useLoad";
import type { NotificationSettings, SwitchKey } from "./types";

const WATCH_OPTIONS: { key: SwitchKey; label: string }[] = [
  { key: "watch_created_boards", label: "Watch boards I create" },
  { key: "watch_created_cards", label: "Watch cards I create" },
  { key: "watch_cards_added_to", label: "Watch cards I am added to" },
];

/** The notification switches of the profile dialog; each change is saved at once. */
export function NotificationSettingsSection() {
  const { data: settings, setData: setSettings, error: loadError } = useLoad<NotificationSettings>("/me/notification-settings");
  const { run, error: saveError } = useAction();
  const error = saveError || loadError;

  const saved = (next: NotificationSettings) => {
    setSettings(next);
    // The tab that shows the desktop notifications may be another one.
    if (typeof BroadcastChannel !== "undefined") {
      const channel = new BroadcastChannel(SETTINGS_CHANNEL);
      channel.postMessage(next);
      channel.close();
    }
  };

  const change = (key: SwitchKey, value: boolean) =>
    run(async () => saved(await api.patch<NotificationSettings>("/me/notification-settings", { [key]: value })));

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
        <PushNotificationSettings settings={settings} change={change} />
        <MailConfirmation onSaved={saved} />
        <MailCopiesSettings settings={settings} onSaved={saved} />
        <DailySummarySettings settings={settings} onSaved={saved} />
        <FormError message={error} />
      </div>
    </fieldset>
  );
}
