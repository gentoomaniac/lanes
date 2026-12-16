import { useEffect, useState, type FormEvent } from "react";
import { api, errorMessage } from "../api";
import type { ServerSettings } from "../types";

/** Login with an OIDC provider; the secret is write-only, and fields from the environment are fixed. */
export function OidcSettings() {
  const [settings, setSettings] = useState<ServerSettings | null>(null);
  const [error, setError] = useState("");
  useEffect(() => {
    api.get<ServerSettings>("/admin/settings").then(setSettings, (e) => setError(errorMessage(e)));
  }, []);

  if (!settings) return error ? <p className="form-error">{error}</p> : <p className="page-message">Loading…</p>;
  return <OidcForm settings={settings} onSaved={setSettings} />;
}

function OidcForm({ settings, onSaved }: { settings: ServerSettings; onSaved: (settings: ServerSettings) => void }) {
  const [issuer, setIssuer] = useState(settings.oidc_issuer);
  const [clientId, setClientId] = useState(settings.oidc_client_id);
  const [secret, setSecret] = useState("");
  const [clearSecret, setClearSecret] = useState(false);
  const [name, setName] = useState(settings.oidc_name);
  const [scopes, setScopes] = useState(settings.oidc_scopes);
  const [error, setError] = useState("");
  const [status, setStatus] = useState("");
  const isFixed = (field: string) => settings.oidc_env_fields.includes(field);

  const save = async (event: FormEvent) => {
    event.preventDefault();
    setError("");
    setStatus("");
    try {
      const saved = await api.patch<ServerSettings>("/admin/settings", {
        // A field from the environment cannot be stored, so it is left out.
        ...(isFixed("issuer") ? {} : { oidc_issuer: issuer }),
        ...(isFixed("client_id") ? {} : { oidc_client_id: clientId }),
        // The stored secret is never sent to the browser, so an empty field leaves it alone.
        ...(isFixed("client_secret") ? {} : clearSecret ? { oidc_client_secret: "" } : secret ? { oidc_client_secret: secret } : {}),
        ...(isFixed("name") ? {} : { oidc_name: name }),
        ...(isFixed("scopes") ? {} : { oidc_scopes: scopes }),
      });
      setSecret("");
      setClearSecret(false);
      onSaved(saved);
      setStatus("Saved.");
    } catch (e) {
      setError(errorMessage(e));
    }
  };

  const fixedHint = (field: string) => isFixed(field) && <span className="hint">Set by the server's environment; change it there.</span>;

  return (
    <form className="admin-section stack" onSubmit={save}>
      <h2>Single sign-on</h2>
      <p className="hint">
        Login with an OIDC provider is {settings.oidc_enabled ? "on" : "off"}. Email and password accounts keep working. An account is linked to a provider account by the
        provider's user id; an existing account with the same email is linked once, and only when the provider says the email is verified, so use a provider you trust.
      </p>
      {settings.oidc_redirect_url ? (
        <p className="hint">
          Redirect address to register at the provider: <code>{settings.oidc_redirect_url}</code>
        </p>
      ) : (
        <p className="form-error">Single sign-on needs the public address of Lanes (Email tab) to know its redirect address; the button stays hidden until it is set.</p>
      )}
      <label>
        Issuer address
        <input type="url" value={issuer} disabled={isFixed("issuer")} onChange={(e) => setIssuer(e.target.value)} placeholder="https://id.example.com/realms/main" />
        {fixedHint("issuer")}
      </label>
      <div className="invite-form">
        <label>
          Client id
          <input value={clientId} disabled={isFixed("client_id")} autoComplete="off" onChange={(e) => setClientId(e.target.value)} />
          {fixedHint("client_id")}
        </label>
        <label>
          Client secret
          <input
            type="password"
            value={secret}
            autoComplete="new-password"
            disabled={clearSecret || isFixed("client_secret")}
            onChange={(e) => setSecret(e.target.value)}
            placeholder={settings.oidc_client_secret_set ? "set, leave empty to keep it" : "not set"}
          />
          {fixedHint("client_secret")}
        </label>
        {settings.oidc_client_secret_set && !isFixed("client_secret") && (
          <label>
            <input type="checkbox" checked={clearSecret} onChange={(e) => setClearSecret(e.target.checked)} />
            Remove the stored secret
          </label>
        )}
      </div>
      <div className="invite-form">
        <label>
          Name on the button
          <input value={name} maxLength={40} disabled={isFixed("name")} onChange={(e) => setName(e.target.value)} />
          {fixedHint("name")}
        </label>
        <label>
          Scopes
          <input value={scopes} disabled={isFixed("scopes")} onChange={(e) => setScopes(e.target.value)} />
          {fixedHint("scopes")}
        </label>
      </div>
      <div className="row">
        <button className="button primary">Save</button>
      </div>
      {error && <p className="form-error">{error}</p>}
      {status && <p className="form-ok">{status}</p>}
    </form>
  );
}
