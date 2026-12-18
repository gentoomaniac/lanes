import { useState } from "react";
import { BUILD_MISMATCH_WARNING, buildLabel, buildsDiffer } from "../buildInfo";
import { webBuild } from "../webBuild";
import { FormError } from "../components/FormError";
import { useAction } from "../useAction";
import { api } from "../api";
import { DEFAULT_PRESET_ID, PRESETS, findPreset } from "../theme/presets";
import { useSession } from "../session";
import { SHORTENING_REFUSED, isShortening } from "./auditRetention";
import { useIsAdminViaSSO } from "./localAdminOnly";
import type { RegistrationMode, ServerSettings } from "../types";
import { useLoad } from "../useLoad";
import { LinkPreviewCache } from "./LinkPreviewCache";
import { DailySummaryAdmin } from "./DailySummaryAdmin";
import { MailCopiesAdmin } from "./MailCopiesAdmin";
import { PushSettings } from "./PushSettings";
import "./admin.css";

const MODES: { value: RegistrationMode; label: string; help: string }[] = [
  { value: "open", label: "Open", help: "Anyone can create an account." },
  { value: "invite", label: "Invite only", help: "New accounts need an invite link from an admin or a team admin." },
  { value: "admin", label: "Admins only", help: "Only instance admins create accounts; people change the password at their first login." },
];

/** Registration, colour theme, uploads, link previews, audit retention, push notifications and integrations. */
export function GeneralTab() {
  const { setInstanceColorTheme } = useSession();
  const isViaSSO = useIsAdminViaSSO();
  const { data: settings, setData: setSettings, error: loadError } = useLoad<ServerSettings>("/admin/settings");
  const { run, error: saveError } = useAction();
  const error = saveError || loadError;

  const save = (change: Partial<ServerSettings>) =>
    run(async () => {
      const updated = await api.patch<ServerSettings>("/admin/settings", change);
      setSettings(updated);
      setInstanceColorTheme(updated.default_color_theme);
    });

  if (!settings) return error ? <p className="form-error">{error}</p> : <p className="page-message">Loading…</p>;
  return (
    <section className="admin-section stack">
      <h2>Registration</h2>
      <div className="mode-options">
        {MODES.map((mode) => (
          <label key={mode.value} className={`mode-option ${settings.registration_mode === mode.value ? "selected" : ""}`}>
            <input type="radio" name="registration-mode" checked={settings.registration_mode === mode.value} onChange={() => void save({ registration_mode: mode.value })} />
            <span>
              <strong>{mode.label}</strong>
              <span className="hint">{mode.help}</span>
            </span>
          </label>
        ))}
      </div>
      <p className="hint">The very first account can always register and becomes an instance admin.</p>
      <h2>Colour theme</h2>
      <DefaultThemeForm key={settings.default_color_theme} theme={settings.default_color_theme} onSave={(theme) => save({ default_color_theme: theme })} />
      <h2>Uploads</h2>
      <MegabytesForm label="Largest file (MB)" max={1024} key={settings.max_upload_mb} megabytes={settings.max_upload_mb} onSave={(megabytes) => save({ max_upload_mb: megabytes })} />
      <MegabytesForm
        label="Storage per user (MiB, 0 is unlimited)"
        min={0}
        max={100000000}
        key={settings.storage_limit_mb}
        megabytes={settings.storage_limit_mb}
        onSave={(megabytes) => save({ storage_limit_mb: megabytes })}
      />
      <p className="hint">What each user may keep uploaded: attachments and board background photos. Single users can get their own limit in the Users tab.</p>
      <h2>Link previews</h2>
      <label className="row checkbox-label">
        <input type="checkbox" checked={settings.link_previews_enabled} onChange={(e) => void save({ link_previews_enabled: e.target.checked })} />
        Show previews of linked web pages on cards (the server fetches the pages and keeps the pictures)
      </label>
      <MegabytesForm
        label="Preview picture cache (MB)"
        max={1048576}
        key={settings.link_preview_cache_mb}
        megabytes={settings.link_preview_cache_mb}
        onSave={(megabytes) => save({ link_preview_cache_mb: megabytes })}
      />
      <MegabytesForm
        label="Largest stored preview picture (KiB)"
        min={16}
        max={5120}
        key={settings.link_preview_image_max_kb}
        megabytes={settings.link_preview_image_max_kb}
        onSave={(kibibytes) => save({ link_preview_image_max_kb: kibibytes })}
      />
      <p className="hint">Pictures and icons over this size are left out of the previews. Preview pictures do not count towards anybody's storage.</p>
      <LinkPreviewCache />
      <h2>Audit log</h2>
      <MegabytesForm
        label="Keep entries for (days, 0 is for ever)"
        min={0}
        max={3650}
        key={settings.audit_retention_days}
        megabytes={settings.audit_retention_days}
        // Kept for ever, every other value would shorten it.
        isDisabled={isViaSSO && settings.audit_retention_days === 0}
        onSave={(days) =>
          isViaSSO && isShortening(settings.audit_retention_days, days)
            ? run(async () => {
                throw new Error(SHORTENING_REFUSED);
              })
            : save({ audit_retention_days: days })
        }
      />
      <p className="hint">
        Older entries are deleted every hour. Changing this needs your password again.
        {isViaSSO && " Your admin right comes from a group of the sign-in provider, so you can only keep entries longer (or for ever), not shorter."}
      </p>
      <h2>List automation</h2>
      <MegabytesForm
        label="Rules per list (1 to 10)"
        min={1}
        max={10}
        key={settings.automation_rules_per_list}
        megabytes={settings.automation_rules_per_list}
        onSave={(rules) => save({ automation_rules_per_list: rules })}
      />
      <MegabytesForm
        label="Actions per rule (1 to 50)"
        min={1}
        max={50}
        key={settings.automation_actions_per_rule}
        megabytes={settings.automation_actions_per_rule}
        onSave={(actions) => save({ automation_actions_per_rule: actions })}
      />
      <p className="hint">What a list's automation may have when it is saved. Rules over a lowered limit keep running; a rule that is too long has to be trimmed to be saved again.</p>
      <h2>Notifications outside the app</h2>
      <PushSettings settings={settings} save={save} onKeysReset={(keyId) => setSettings({ ...settings, vapid_key_id: keyId })} />
      <MailCopiesAdmin settings={settings} save={save} />
      <DailySummaryAdmin settings={settings} save={save} />
      <h2>Integrations</h2>
      <TrelloKeyForm key={settings.trello_api_key} apiKey={settings.trello_api_key} onSave={(apiKey) => save({ trello_api_key: apiKey })} />
      <FormError message={error} />
      <p className="hint build-info">Server: {buildLabel(settings)}</p>
      <p className="hint build-info">Web app: {buildLabel(webBuild)}</p>
      {buildsDiffer(settings, webBuild) && <p className="warning-note">{BUILD_MISMATCH_WARNING}</p>}
    </section>
  );
}

/** The colour theme of everybody who has not picked one: a preset, or a theme string. */
function DefaultThemeForm({ theme, onSave }: { theme: string; onSave: (theme: string) => Promise<unknown> }) {
  const [value, setValue] = useState(theme);
  return (
    <>
      <p className="hint">Used by everyone who has not picked a theme of their own. People change theirs in their profile.</p>
      <form
        className="invite-form"
        onSubmit={(e) => {
          e.preventDefault();
          void onSave(value);
        }}
      >
        <select aria-label="Preset theme" value={findPreset(value) ? value : ""} onChange={(e) => void onSave(e.target.value)}>
          <option value="">Lanes (built in)</option>
          {PRESETS.filter((preset) => preset.id !== DEFAULT_PRESET_ID).map((preset) => (
            <option key={preset.id} value={preset.id}>
              {preset.name}
            </option>
          ))}
        </select>
        <input aria-label="Theme string" placeholder="or a theme string: #5c5878,#ffffff" value={value} onChange={(e) => setValue(e.target.value)} />
        <button className="button">Save</button>
      </form>
    </>
  );
}

function TrelloKeyForm({ apiKey, onSave }: { apiKey: string; onSave: (apiKey: string) => Promise<unknown> }) {
  const [value, setValue] = useState(apiKey);
  return (
    <form
      className="invite-form"
      onSubmit={(e) => {
        e.preventDefault();
        void onSave(value);
      }}
    >
      <label>
        Trello API key
        <input value={value} onChange={(e) => setValue(e.target.value)} maxLength={128} autoComplete="off" spellCheck={false} />
      </label>
      <button type="submit" className="button primary" disabled={value.trim() === apiKey}>
        Save
      </button>
      <p className="hint">
        With a key, people can import their Trello account: they log in at Trello and pick boards. Create a Power-Up at trello.com/power-ups/admin, add your Lanes address as an
        allowed origin and paste its API key here. Without a key, people paste their own key and token.
      </p>
    </form>
  );
}

function MegabytesForm({
  label,
  min = 1,
  max,
  megabytes,
  isDisabled = false,
  onSave,
}: {
  label: string;
  min?: number;
  max: number;
  megabytes: number;
  isDisabled?: boolean;
  onSave: (megabytes: number) => Promise<unknown>;
}) {
  const [value, setValue] = useState(String(megabytes));
  return (
    <form
      className="invite-form megabytes-form"
      onSubmit={(e) => {
        e.preventDefault();
        void onSave(Number(value));
      }}
    >
      <label>
        {label}
        <input type="number" min={min} max={max} required disabled={isDisabled} value={value} onChange={(e) => setValue(e.target.value)} />
      </label>
      <button type="submit" className="button primary" disabled={isDisabled || Number(value) === megabytes}>
        Save
      </button>
    </form>
  );
}
