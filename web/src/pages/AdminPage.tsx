import { useEffect, useState } from "react";
import { api, errorMessage } from "../api";
import { DEFAULT_PRESET_ID, PRESETS, findPreset } from "../theme/presets";
import { InviteLinks } from "../components/InviteLinks";
import { LinkTypeEditor } from "../components/LinkTypeEditor";
import { useSession } from "../session";
import type { RegistrationMode, ServerSettings, Team } from "../types";
import { AuditLogTab } from "./AuditLogTab";
import { BoardsTab } from "./BoardsTab";
import { MailSettings } from "./MailSettings";
import { OidcSettings } from "./OidcSettings";
import { OverviewTab } from "./OverviewTab";
import { UsersTab } from "./UsersTab";
import "./admin.css";

const TABS = ["Overview", "General", "Email", "Single sign-on", "Users", "Boards", "Invites", "Link types", "Audit log"] as const;
type Tab = (typeof TABS)[number];

const MODES: { value: RegistrationMode; label: string; help: string }[] = [
  { value: "open", label: "Open", help: "Anyone can create an account." },
  { value: "invite", label: "Invite only", help: "New accounts need an invite link from an admin or a team admin." },
  { value: "admin", label: "Admins only", help: "Only instance admins create accounts; people change the password at their first login." },
];

/** Settings of the whole server; instance admins only. New settings become more tabs or fields. */
export function AdminPage() {
  const { user } = useSession();
  const [tab, setTab] = useState<Tab>("Overview");
  if (!user?.is_admin) return <p className="page-message">Only instance admins can open the server settings.</p>;

  return (
    <main className="page">
      <h1>Server settings</h1>
      <div className="segmented admin-tabs" role="tablist">
        {TABS.map((name) => (
          <button key={name} role="tab" aria-selected={tab === name} className={tab === name ? "selected" : ""} onClick={() => setTab(name)}>
            {name}
          </button>
        ))}
      </div>
      {tab === "General" && <GeneralTab />}
      {tab === "Overview" && <OverviewTab />}
      {tab === "Email" && <MailSettings />}
      {tab === "Single sign-on" && <OidcSettings />}
      {tab === "Users" && <UsersTab />}
      {tab === "Boards" && <BoardsTab />}
      {tab === "Invites" && <InvitesTab />}
      {tab === "Link types" && <LinkTypesTab />}
      {tab === "Audit log" && <AuditLogTab />}
    </main>
  );
}

function GeneralTab() {
  const { setInstanceColorTheme } = useSession();
  const [settings, setSettings] = useState<ServerSettings | null>(null);
  const [error, setError] = useState("");

  useEffect(() => {
    api.get<ServerSettings>("/admin/settings").then(setSettings, (e) => setError(errorMessage(e)));
  }, []);

  const save = async (change: Partial<ServerSettings>) => {
    setError("");
    try {
      const updated = await api.patch<ServerSettings>("/admin/settings", change);
      setSettings(updated);
      setInstanceColorTheme(updated.default_color_theme);
    } catch (e) {
      setError(errorMessage(e));
    }
  };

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
      <h2>Audit log</h2>
      <MegabytesForm
        label="Keep entries for (days, 0 is for ever)"
        min={0}
        max={3650}
        key={settings.audit_retention_days}
        megabytes={settings.audit_retention_days}
        onSave={(days) => save({ audit_retention_days: days })}
      />
      <p className="hint">Older entries are deleted every hour. Changing this needs your password again.</p>
      <h2>Integrations</h2>
      <TrelloKeyForm key={settings.trello_api_key} apiKey={settings.trello_api_key} onSave={(apiKey) => save({ trello_api_key: apiKey })} />
      {error && <p className="form-error">{error}</p>}
      <p className="hint build-info">{buildLabel(settings.version, settings.commit)}</p>
    </section>
  );
}

function buildLabel(version: string, commit: string) {
  if (!version || version === "dev" || version === "unknown") return "Lanes development build";
  return commit === "unknown" ? `Lanes ${version}` : `Lanes ${version} (commit ${commit.slice(0, 7)})`;
}

/** The colour theme of everybody who has not picked one: a preset, or a theme string. */
function DefaultThemeForm({ theme, onSave }: { theme: string; onSave: (theme: string) => Promise<void> }) {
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

function TrelloKeyForm({ apiKey, onSave }: { apiKey: string; onSave: (apiKey: string) => Promise<void> }) {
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

function MegabytesForm({ label, min = 1, max, megabytes, onSave }: { label: string; min?: number; max: number; megabytes: number; onSave: (megabytes: number) => Promise<void> }) {
  const [value, setValue] = useState(String(megabytes));
  return (
    <form
      className="invite-form"
      onSubmit={(e) => {
        e.preventDefault();
        void onSave(Number(value));
      }}
    >
      <label>
        {label}
        <input type="number" min={min} max={max} required value={value} onChange={(e) => setValue(e.target.value)} />
      </label>
      <button type="submit" className="button primary" disabled={Number(value) === megabytes}>
        Save
      </button>
    </form>
  );
}

function InvitesTab() {
  const [teams, setTeams] = useState<Team[]>([]);
  useEffect(() => {
    api.get<Team[]>("/teams").then(setTeams, () => setTeams([]));
  }, []);
  return (
    <section className="admin-section">
      <h2>Invite links</h2>
      <p className="hint">Links for the whole server, or for one of your teams (the new user joins it).</p>
      <InviteLinks teams={teams} />
    </section>
  );
}

function LinkTypesTab() {
  return (
    <section className="admin-section">
      <h2>Link types</h2>
      <p className="hint">Global types can link cards of any board. Boards can add their own types in their settings.</p>
      <LinkTypeEditor boardId={null} />
    </section>
  );
}
