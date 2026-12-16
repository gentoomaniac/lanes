import { useState } from "react";
import { FormError } from "../components/FormError";
import type { NotificationSettings } from "../notifications/types";
import { canShowNotifications } from "./support";

const HTTPS_DOCS = "https://github.com/gentoomaniac/lanes/blob/main/docs/configuration.md#public-url-and-https";

const KINDS: { key: keyof NotificationSettings; label: string }[] = [
  { key: "browser_chat_messages", label: "Every chat message in my channels (also listed under Notifications)" },
  { key: "browser_mentions", label: "Mentions of me" },
  { key: "browser_card_updates", label: "Updates on cards I watch" },
  { key: "browser_added", label: "Being added to a card, board or team" },
  { key: "browser_due_soon", label: "Cards that are due soon" },
];

interface Props {
  settings: NotificationSettings | null;
  /** Saves the change and shows a failure itself. */
  change: (key: keyof NotificationSettings, value: boolean) => Promise<unknown>;
}

/** The desktop notification switches inside the Notifications fieldset of the profile dialog. */
export function BrowserNotificationSettings({ settings, change }: Props) {
  const [error, setError] = useState("");
  const isAvailable = canShowNotifications();

  // The permission prompt needs the click that turns the switch on.
  const toggleMaster = async (isOn: boolean) => {
    setError("");
    if (isOn && (await Notification.requestPermission()) !== "granted") {
      setError("Your browser blocks notifications from this site. Allow them in the site settings of the browser, then try again.");
      return;
    }
    await change("browser_notifications", isOn);
  };

  return (
    <div className="stack">
      <h3>Desktop notifications</h3>
      {!isAvailable ? (
        <p className="hint">
          Your browser only shows notifications for pages served over HTTPS (or from localhost). Set up HTTPS, see{" "}
          <a href={HTTPS_DOCS} target="_blank" rel="noreferrer">
            Public URL and HTTPS
          </a>
          .
        </p>
      ) : (
        <>
          <label className="picker-row">
            <input type="checkbox" checked={settings?.browser_notifications ?? false} disabled={!settings} onChange={(event) => void toggleMaster(event.target.checked)} /> Show desktop notifications in this browser
          </label>
          {settings?.browser_notifications && Notification.permission !== "granted" && (
            <p className="form-error">This browser does not allow notifications from this site. Allow them in its site settings, or turn this off and on again.</p>
          )}
          {KINDS.map(({ key, label }) => (
            <label key={key} className="picker-row">
              <input type="checkbox" checked={settings?.[key] ?? false} disabled={!settings?.browser_notifications} onChange={(event) => void change(key, event.target.checked)} /> {label}
            </label>
          ))}
          <label className="picker-row">
            <input type="checkbox" checked={settings?.browser_only_hidden ?? false} disabled={!settings?.browser_notifications} onChange={(event) => void change("browser_only_hidden", event.target.checked)} /> Only when the Lanes tab is hidden
          </label>
          <p className="hint">One open Lanes tab shows them for the whole browser; your own actions never notify you.</p>
        </>
      )}
      <FormError message={error} />
    </div>
  );
}
