import type { ServerSettings } from "../types";

interface Props {
  settings: ServerSettings;
  save: (change: Partial<ServerSettings>) => Promise<unknown>;
}

/** The summary email part of the "Notifications outside the app" card: whether people may get it. */
export function DailySummaryAdmin({ settings, save }: Props) {
  return (
    <div className="stack">
      <label className="row checkbox-label">
        <input type="checkbox" checked={settings.daily_summary_enabled} onChange={(e) => void save({ daily_summary_enabled: e.target.checked })} />
        Summary email: let people get a daily or weekly summary of their cards by mail
      </label>
      {!settings.mail_enabled && <p className="hint">Nothing is sent while email is off (set it up under Email).</p>}
      <p className="hint">
        People turn it on themselves and only for an address they confirmed with a link. It is one mail a day at most per person, at the hour they chose, and none when there is nothing to
        say. It is separate from the mail copies: turning one off leaves the other as it is.
      </p>
    </div>
  );
}
