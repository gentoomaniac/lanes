import { useState, type FormEvent } from "react";
import { api, errorMessage } from "../api";
import { FormError } from "../components/FormError";
import type { ServerSettings } from "../types";
import { useLoad } from "../useLoad";
import { LOCAL_ADMIN_ONLY, useIsAdminViaSSO } from "./localAdminOnly";

const TLS_MODES = [
  { value: "starttls", label: "STARTTLS (usually port 587)" },
  { value: "tls", label: "TLS from the start (usually port 465)" },
  { value: "none", label: "None (only for a trusted local relay)" },
];

/** SMTP and link settings, and a button that sends a test mail to the admin. */
export function MailSettings() {
  const { data: settings, setData: setSettings, error } = useLoad<ServerSettings>("/admin/settings");

  if (!settings) return error ? <p className="form-error">{error}</p> : <p className="page-message">Loading…</p>;
  return <MailForm settings={settings} onSaved={setSettings} />;
}

function MailForm({ settings, onSaved }: { settings: ServerSettings; onSaved: (settings: ServerSettings) => void }) {
  const isViaSSO = useIsAdminViaSSO();
  const [host, setHost] = useState(settings.smtp_host);
  const [port, setPort] = useState(String(settings.smtp_port));
  const [tls, setTls] = useState(settings.smtp_tls);
  const [username, setUsername] = useState(settings.smtp_username);
  const [password, setPassword] = useState("");
  const [clearPassword, setClearPassword] = useState(false);
  const [fromAddress, setFromAddress] = useState(settings.smtp_from_address);
  const [fromName, setFromName] = useState(settings.smtp_from_name);
  const [replyTo, setReplyTo] = useState(settings.smtp_reply_to);
  const [publicUrl, setPublicUrl] = useState(settings.public_url);
  const [error, setError] = useState("");
  const [status, setStatus] = useState("");

  const save = async (event: FormEvent) => {
    event.preventDefault();
    setError("");
    setStatus("");
    try {
      const saved = await api.patch<ServerSettings>("/admin/settings", {
        smtp_host: host,
        smtp_port: Number(port),
        smtp_tls: tls,
        smtp_username: username,
        // The stored password is never sent to the browser, so an empty field leaves it alone.
        ...(clearPassword ? { smtp_password: "" } : password ? { smtp_password: password } : {}),
        smtp_from_address: fromAddress,
        smtp_from_name: fromName,
        smtp_reply_to: replyTo,
        public_url: publicUrl,
      });
      setPassword("");
      setClearPassword(false);
      onSaved(saved);
      setStatus("Saved.");
    } catch (e) {
      setError(errorMessage(e));
    }
  };

  const sendTest = async () => {
    setError("");
    setStatus("");
    try {
      const sent = await api.post<{ sent_to: string }>("/admin/settings/test-mail");
      setStatus(`Test mail sent to ${sent.sent_to}.`);
    } catch (e) {
      setError(errorMessage(e));
    }
  };

  return (
    <form className="admin-section stack" onSubmit={save}>
      <p className="hint">
        Email is {settings.mail_enabled ? "on" : "off"}.
        {!settings.mail_enabled && " It turns on when the server, the sender address and the public address are set."} With email on, people can reset a forgotten password and invite links can
        be sent by mail.
      </p>
      <div className="invite-form">
        <label>
          SMTP server
          <input value={host} onChange={(e) => setHost(e.target.value)} placeholder="smtp.example.com" />
        </label>
        <label>
          Port
          <input type="number" min={1} max={65535} required value={port} onChange={(e) => setPort(e.target.value)} />
        </label>
        <label>
          Connection security
          <select value={tls} onChange={(e) => setTls(e.target.value)}>
            {TLS_MODES.map((mode) => (
              <option key={mode.value} value={mode.value}>
                {mode.label}
              </option>
            ))}
          </select>
        </label>
      </div>
      <div className="invite-form">
        <label>
          User name
          <input value={username} autoComplete="off" onChange={(e) => setUsername(e.target.value)} placeholder="empty: no login" />
        </label>
        <label>
          Password
          <input
            type="password"
            value={password}
            autoComplete="new-password"
            disabled={clearPassword}
            onChange={(e) => setPassword(e.target.value)}
            placeholder={settings.smtp_password_set ? "stored, leave empty to keep it" : "not set"}
          />
        </label>
        {settings.smtp_password_set && (
          <label>
            <input type="checkbox" checked={clearPassword} onChange={(e) => setClearPassword(e.target.checked)} />
            Remove the stored password
          </label>
        )}
      </div>
      <div className="invite-form">
        <label>
          Sender address
          <input type="email" value={fromAddress} onChange={(e) => setFromAddress(e.target.value)} placeholder="lanes@example.com" />
        </label>
        <label>
          Sender name
          <input value={fromName} onChange={(e) => setFromName(e.target.value)} />
        </label>
        <label>
          Reply-To address (optional)
          <input type="email" value={replyTo} onChange={(e) => setReplyTo(e.target.value)} placeholder="empty: none" />
        </label>
      </div>
      <label>
        Public address of Lanes
        <input type="url" value={publicUrl} onChange={(e) => setPublicUrl(e.target.value)} placeholder="https://lanes.example.com" />
        <span className="hint">Links in emails start with this address.</span>
      </label>
      <div className="row">
        <button className="button primary" disabled={isViaSSO} title={isViaSSO ? LOCAL_ADMIN_ONLY : undefined}>
          Save
        </button>
        <button type="button" className="button" disabled={!settings.mail_enabled} onClick={() => void sendTest()}>
          Send test mail to me
        </button>
      </div>
      {status && <p className="hint">{status}</p>}
      <FormError message={error} />
    </form>
  );
}
