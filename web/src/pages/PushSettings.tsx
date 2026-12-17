import { useState } from "react";
import { api } from "../api";
import { FormError } from "../components/FormError";
import { useConfirm } from "../components/Confirm";
import type { ServerSettings } from "../types";
import { useAction } from "../useAction";

interface Props {
  settings: ServerSettings;
  save: (change: Partial<ServerSettings>) => Promise<unknown>;
  /** Called with the id of the new key after the push keys were reset. */
  onKeysReset: (keyId: string) => void;
}

/** The push part of the "Notifications outside the app" card: the switch and the key reset. */
export function PushSettings({ settings, save, onKeysReset }: Props) {
  const { run, error, isBusy } = useAction();
  const confirm = useConfirm();
  const hasHttpsAddress = settings.public_url.startsWith("https://");

  const resetKeys = () =>
    run(async () => {
      const isConfirmed = await confirm({
        title: "Reset push keys",
        message: "Every browser that turned push notifications on stops getting them until its owner turns them on again. Do this only if the keys may have leaked.",
        confirmLabel: "Reset push keys",
        danger: true,
      });
      if (!isConfirmed) return;
      const answer = await api.post<{ vapid_key_id: string }>("/admin/push/reset-keys");
      onKeysReset(answer.vapid_key_id);
    });

  return (
    <div className="stack">
      <label className="row checkbox-label">
        <input type="checkbox" checked={settings.push_enabled} disabled={!hasHttpsAddress && !settings.push_enabled} onChange={(e) => void save({ push_enabled: e.target.checked })} />
        Push notifications: let browsers get notifications when Lanes is closed
      </label>
      {!hasHttpsAddress && <p className="hint">Push needs a public URL that starts with https:// (set it under Email).</p>}
      <p className="hint">
        The notifications are encrypted for the browser; the push service of the browser maker (Google, Mozilla, Apple or Microsoft) only passes them on. The server needs to reach
        those services over HTTPS.
      </p>
      <ExtraHostsForm key={settings.push_extra_hosts} hosts={settings.push_extra_hosts} onSave={(hosts) => save({ push_extra_hosts: hosts })} />
      <div className="row">
        <button className="button" disabled={isBusy} onClick={() => void resetKeys()}>
          Reset push keys
        </button>
        {settings.vapid_key_id && <span className="hint">Current key: {settings.vapid_key_id}</span>}
      </div>
      <FormError message={error} />
    </div>
  );
}

/** Push services besides the known ones; changing them needs the password again. */
function ExtraHostsForm({ hosts, onSave }: { hosts: string; onSave: (hosts: string) => Promise<unknown> }) {
  const [value, setValue] = useState(hosts);
  return (
    <form
      className="invite-form"
      onSubmit={(e) => {
        e.preventDefault();
        void onSave(value);
      }}
    >
      <label>
        More push services (host names, comma separated)
        <input value={value} onChange={(e) => setValue(e.target.value)} placeholder="push.example.com" autoComplete="off" spellCheck={false} />
      </label>
      <button type="submit" className="button primary" disabled={value.trim() === hosts}>
        Save
      </button>
      <p className="hint">
        For a self-hosted push server. A name also covers its subdomains. A host listed here gets a signed token that it can reuse for up to 12 hours, so add only hosts you trust. Changing
        this needs your password again.
      </p>
    </form>
  );
}
