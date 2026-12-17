import type { ServerSettings } from "../types";

interface Props {
  settings: ServerSettings;
  save: (change: Partial<ServerSettings>) => Promise<unknown>;
}

/** The mail part of the "Notifications outside the app" card: whether people may get their notifications by mail. */
export function MailCopiesAdmin({ settings, save }: Props) {
  return (
    <div className="stack">
      <label className="row checkbox-label">
        <input type="checkbox" checked={settings.notification_mail_enabled} onChange={(e) => void save({ notification_mail_enabled: e.target.checked })} />
        Mail copies: let people get their unread notifications by mail
      </label>
      {!settings.mail_enabled && <p className="hint">Nothing is sent while email is off (set it up under Email).</p>}
      <p className="hint">
        People turn it on themselves and only for an address they confirmed with a link. One mail at most every 5 to 60 minutes (their choice) and 24 a day each. Turn it off if your mail
        server has a small quota.
      </p>
    </div>
  );
}
