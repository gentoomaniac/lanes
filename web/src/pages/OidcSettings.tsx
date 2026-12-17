import { useState, type FormEvent, type ReactNode } from "react";
import { api, errorMessage } from "../api";
import { CopyButton } from "../components/CopyField";
import { FormError } from "../components/FormError";
import { ProviderIcon } from "../components/ProviderIcon";
import { OidcGroups } from "./OidcGroups";
import type { ServerSettings } from "../types";
import { useLoad } from "../useLoad";
import { LOCAL_ADMIN_ONLY, useIsAdminViaSSO } from "./localAdminOnly";

/** Login with an OIDC provider; the secret is write-only, and fields from the environment are fixed. */
export function OidcSettings() {
  const { data: settings, setData: setSettings, error } = useLoad<ServerSettings>("/admin/settings");

  if (!settings) return error ? <p className="form-error">{error}</p> : <p className="page-message">Loading…</p>;
  return (
    <>
      <OidcForm settings={settings} onSaved={setSettings} />
      <OidcGroups settings={settings} onSaved={setSettings} />
      <ClientForm
        provider="google"
        title="Google"
        settings={settings}
        onSaved={setSettings}
        guide={
          <ol>
            <li>
              Open the <a href="https://console.cloud.google.com/apis/credentials" target="_blank" rel="noreferrer">Google Cloud Console, APIs &amp; Services, Credentials</a> (pick or create a
              project). Newer consoles call this area Google Auth Platform, Clients.
            </li>
            <li>
              Set up the OAuth consent screen (<a href="https://console.cloud.google.com/apis/credentials/consent" target="_blank" rel="noreferrer">consent screen</a>): app name and your email; the
              scopes are <code>openid</code>, <code>email</code> and <code>profile</code>.
            </li>
            <li>
              Under Audience, choose who may sign in: <b>Internal</b> lets only the accounts of your Google Workspace organization in;{" "}
              <b>External</b> lets any Google account in. An External app starts in Testing, where only the test users you list can
              sign in (up to 100); publish it (Publish app, In production) to open it to everyone. With only these three scopes
              publishing needs no app verification; Google shows the app name and logo to everyone only after brand verification
              (Branding page), until then the consent screen names your domain.
            </li>
            <li>Create credentials, OAuth client ID, application type Web application.</li>
            <li>
              Add this as an authorized redirect URI: <RedirectAddress url={settings.oidc_redirect_url} />
            </li>
            <li>Copy the client ID and the client secret into the fields above and save.</li>
          </ol>
        }
      />
      <ClientForm
        provider="github"
        title="GitHub"
        settings={settings}
        onSaved={setSettings}
        guide={
          <ol>
            <li>
              Open <a href="https://github.com/settings/developers" target="_blank" rel="noreferrer">GitHub, Settings, Developer settings, OAuth Apps</a> and choose New OAuth App. A GitHub App is
              not needed.
            </li>
            <li>Application name: anything; homepage URL: the public address of Lanes (the public address of the Email tab).</li>
            <li>
              Authorization callback URL: <RedirectAddress url={settings.oidc_redirect_url} />
            </li>
            <li>Register the application, then Generate a new client secret.</li>
            <li>Copy the client ID and the client secret into the fields above and save.</li>
          </ol>
        }
        note="GitHub cannot show that you are at the keyboard right now, so a GitHub sign-in never opens the password confirmation window and cannot replace the password for sensitive changes."
      />
    </>
  );
}

/** The redirect address with a button that copies it, shown inside the setup guides. */
function RedirectAddress({ url }: { url: string }) {
  if (!url) return <em>set the public address in the Email tab first</em>;
  return (
    <>
      <code>{url}</code>{" "}
      <CopyButton text={url} />
    </>
  );
}

/** What a form tells about a field the server's environment fixes. */
function FixedHint({ envFields, field }: { envFields: string[]; field: string }) {
  return envFields.includes(field) ? <span className="hint">Set by the server's environment; change it there.</span> : null;
}

/** The client id and the write-only client secret that every login provider form has. */
function useClientCredentials(initialClientId: string) {
  const [clientId, setClientId] = useState(initialClientId);
  const [secret, setSecret] = useState("");
  const [clearSecret, setClearSecret] = useState(false);
  return {
    clientId,
    setClientId,
    secret,
    setSecret,
    clearSecret,
    setClearSecret,
    /** The settings to save as `<prefix>_client_id` and `<prefix>_client_secret`. */
    patch(prefix: string, envFields: string[]) {
      return {
        // A field from the environment cannot be stored, so it is left out.
        ...(envFields.includes("client_id") ? {} : { [`${prefix}_client_id`]: clientId }),
        // The stored secret is never sent to the browser, so an empty field leaves it alone.
        ...(envFields.includes("client_secret") ? {} : clearSecret ? { [`${prefix}_client_secret`]: "" } : secret ? { [`${prefix}_client_secret`]: secret } : {}),
      };
    },
    /** After a save, the typed secret is gone from the form. */
    forgetSecret() {
      setSecret("");
      setClearSecret(false);
    },
  };
}

/** The client id and secret inputs of a provider form: an empty secret keeps the stored one, the checkbox clears it. */
function ClientCredentialFields({
  credentials,
  isSecretSet,
  envFields,
}: {
  credentials: ReturnType<typeof useClientCredentials>;
  isSecretSet: boolean;
  envFields: string[];
}) {
  const isSecretFixed = envFields.includes("client_secret");
  return (
    <div className="invite-form">
      <label>
        Client id
        <input value={credentials.clientId} disabled={envFields.includes("client_id")} autoComplete="off" onChange={(e) => credentials.setClientId(e.target.value)} />
        <FixedHint envFields={envFields} field="client_id" />
      </label>
      <label>
        Client secret
        <input
          type="password"
          value={credentials.secret}
          autoComplete="new-password"
          disabled={credentials.clearSecret || isSecretFixed}
          onChange={(e) => credentials.setSecret(e.target.value)}
          placeholder={isSecretSet ? "set, leave empty to keep it" : "not set"}
        />
        <FixedHint envFields={envFields} field="client_secret" />
      </label>
      {isSecretSet && !isSecretFixed && (
        <label>
          <input type="checkbox" checked={credentials.clearSecret} onChange={(e) => credentials.setClearSecret(e.target.checked)} />
          Remove the stored secret
        </label>
      )}
    </div>
  );
}

/** A provider whose endpoints are fixed (Google, GitHub): only the client id and secret are set. */
function ClientForm({
  provider,
  title,
  settings,
  onSaved,
  guide,
  note,
}: {
  provider: "google" | "github";
  title: string;
  settings: ServerSettings;
  onSaved: (settings: ServerSettings) => void;
  guide: ReactNode;
  note?: string;
}) {
  const isViaSSO = useIsAdminViaSSO();
  const isSecretSet = settings[`${provider}_client_secret_set`];
  const envFields = settings[`${provider}_env_fields`];
  const isEnabled = settings[`${provider}_enabled`];
  const credentials = useClientCredentials(settings[`${provider}_client_id`]);
  const [error, setError] = useState("");
  const [status, setStatus] = useState("");

  const save = async (event: FormEvent) => {
    event.preventDefault();
    setError("");
    setStatus("");
    try {
      const saved = await api.patch<ServerSettings>("/admin/settings", credentials.patch(provider, envFields));
      credentials.forgetSecret();
      onSaved(saved);
      setStatus("Saved.");
    } catch (e) {
      setError(errorMessage(e));
    }
  };

  return (
    <form className="admin-section stack" onSubmit={save}>
      <h2 className="row">
        <ProviderIcon id={provider} /> {title}
      </h2>
      <p className="hint">
        The {title} button is {isEnabled ? "on" : "off"}; it needs the client id, the client secret and the public address.
      </p>
      {note && <p className="hint">{note}</p>}
      <details className="setup-guide">
        <summary>How to set up {title}</summary>
        {guide}
      </details>
      <ClientCredentialFields credentials={credentials} isSecretSet={isSecretSet} envFields={envFields} />
      <div className="row">
        <button className="button primary" disabled={isViaSSO} title={isViaSSO ? LOCAL_ADMIN_ONLY : undefined}>
          Save
        </button>
      </div>
      <FormError message={error} />
      {status && <p className="form-ok">{status}</p>}
    </form>
  );
}

function OidcForm({ settings, onSaved }: { settings: ServerSettings; onSaved: (settings: ServerSettings) => void }) {
  const isViaSSO = useIsAdminViaSSO();
  const [issuer, setIssuer] = useState(settings.oidc_issuer);
  const credentials = useClientCredentials(settings.oidc_client_id);
  const [name, setName] = useState(settings.oidc_name);
  const [scopes, setScopes] = useState(settings.oidc_scopes);
  const [isRPLogout, setIsRPLogout] = useState(settings.oidc_rp_logout);
  const [error, setError] = useState("");
  const [status, setStatus] = useState("");
  const envFields = settings.oidc_env_fields;
  const isFixed = (field: string) => envFields.includes(field);

  const save = async (event: FormEvent) => {
    event.preventDefault();
    setError("");
    setStatus("");
    try {
      const saved = await api.patch<ServerSettings>("/admin/settings", {
        // A field from the environment cannot be stored, so it is left out.
        ...(isFixed("issuer") ? {} : { oidc_issuer: issuer }),
        ...credentials.patch("oidc", envFields),
        ...(isFixed("name") ? {} : { oidc_name: name }),
        ...(isFixed("scopes") ? {} : { oidc_scopes: scopes }),
        ...(isFixed("rp_logout") ? {} : { oidc_rp_logout: isRPLogout }),
      });
      credentials.forgetSecret();
      onSaved(saved);
      setStatus("Saved.");
    } catch (e) {
      setError(errorMessage(e));
    }
  };

  return (
    <form className="admin-section stack" onSubmit={save}>
      <h2>Single sign-on with OIDC</h2>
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
      <details className="setup-guide">
        <summary>How to set up an OIDC provider</summary>
        <ol>
          <li>In your provider (Keycloak, Authentik, Zitadel, ...) create a confidential client for the authorization code flow.</li>
          <li>
            Allow this redirect URI: <RedirectAddress url={settings.oidc_redirect_url} />
          </li>
          <li>
            Enter the issuer address (the one whose <code>/.well-known/openid-configuration</code> the provider serves), the client id and the client secret below. The scopes must include{" "}
            <code>openid</code>; <code>email</code> and <code>profile</code> are needed for the email and the name.
          </li>
        </ol>
      </details>
      <label>
        Issuer address
        <input type="url" value={issuer} disabled={isFixed("issuer")} onChange={(e) => setIssuer(e.target.value)} placeholder="https://id.example.com/realms/main" />
        <FixedHint envFields={envFields} field="issuer" />
      </label>
      <ClientCredentialFields credentials={credentials} isSecretSet={settings.oidc_client_secret_set} envFields={envFields} />
      <div className="invite-form">
        <label>
          Name on the button
          <input value={name} maxLength={40} disabled={isFixed("name")} onChange={(e) => setName(e.target.value)} />
          <FixedHint envFields={envFields} field="name" />
        </label>
        <label>
          Scopes
          <input value={scopes} disabled={isFixed("scopes")} onChange={(e) => setScopes(e.target.value)} />
          <FixedHint envFields={envFields} field="scopes" />
        </label>
      </div>
      <label className="row checkbox-label">
        <input type="checkbox" checked={isRPLogout} disabled={isFixed("rp_logout")} onChange={(e) => setIsRPLogout(e.target.checked)} />
        Sign out at the provider as well
      </label>
      <FixedHint envFields={envFields} field="rp_logout" />
      <p className="hint">
        When someone logs out of Lanes after an SSO login, their browser goes on to the provider's sign-out page and comes back to the login page. For that the provider must allow this
        address as a post-logout redirect URI: <RedirectAddress url={settings.oidc_post_logout_url} /> The switch applies to logins made after it was turned on; older sessions log out
        of Lanes only. Lanes keeps the ID token of such a login until the session ends, to tell the provider whom to sign out; switching this off deletes the stored tokens.
      </p>
      <div className="row">
        <button className="button primary" disabled={isViaSSO} title={isViaSSO ? LOCAL_ADMIN_ONLY : undefined}>
          Save
        </button>
      </div>
      <FormError message={error} />
      {status && <p className="form-ok">{status}</p>}
    </form>
  );
}
