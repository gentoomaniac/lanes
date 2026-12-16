import { useCallback, useEffect, useRef, useState, type ChangeEvent, type FormEvent } from "react";
import { api, errorMessage } from "../../api";
import { useSearchParams } from "react-router";
import { Avatar } from "../../components/Avatar";
import { AVATAR_TYPES, avatarFileProblem } from "../../components/avatarFile";
import { FormError } from "../../components/FormError";
import { ProviderIcon } from "../../components/ProviderIcon";
import { SignOutEverywhereSection } from "../../components/SignOutEverywhereSection";
import { StorageSection } from "../../components/StorageSection";
import { useSession } from "../../session";
import type { Identities, RegistrationInfo, User } from "../../types";
import { useProfilePatch } from "./useProfilePatch";

export const AVATAR_COLORS = ["#5c5878", "#17714b", "#b92d26", "#a54800", "#7a4fb0", "#0f766e", "#cd519d", "#596273"];

/** Name, email, avatar, linked accounts, password and storage of the logged-in user. */
export function ProfilePage() {
  const { user, setUser } = useSession();
  const { patchProfile, error, setError, message, setMessage } = useProfilePatch();
  const [name, setName] = useState(user?.name ?? "");
  const [currentPassword, setCurrentPassword] = useState("");
  const [newPassword, setNewPassword] = useState("");
  // While a picture uploads, it is shown as the avatar already.
  const [uploading, setUploading] = useState<{ previewUrl: string; progress: number } | null>(null);
  const fileInput = useRef<HTMLInputElement>(null);
  const [identities, setIdentities] = useState<Identities | null>(null);
  const [loginProviders, setLoginProviders] = useState<RegistrationInfo["login_providers"]>([]);
  // The outcomes of the linked accounts show inside their section: it is at the top of a long page.
  const [accountsError, setAccountsError] = useState("");
  const [accountsMessage, setAccountsMessage] = useState("");
  useEffect(() => {
    api.get<Identities>("/me/identities").then(setIdentities, (e) => setAccountsError(`Could not load the linked accounts: ${errorMessage(e)}`));
    api.get<RegistrationInfo>("/auth/registration").then(
      (info) => setLoginProviders(info.login_providers),
      (e) => setAccountsError(`Could not load the login providers: ${errorMessage(e)}`),
    );
  }, []);
  // The login page sends people here with ?link=<provider> after a login that needs linking.
  const highlighted = useSearchParams()[0].get("link");
  // A stable callback, so that it only runs when the row appears and not on every render.
  const scrollIntoView = useCallback((row: HTMLElement | null) => row?.scrollIntoView({ block: "center" }), []);
  if (!user) return null;

  const chooseAvatar = async (event: ChangeEvent<HTMLInputElement>) => {
    const file = event.target.files?.[0];
    event.target.value = "";
    if (!file) return;
    setError("");
    setMessage("");
    const problem = avatarFileProblem(file);
    if (problem) return setError(problem);
    const previewUrl = URL.createObjectURL(file);
    setUploading({ previewUrl, progress: 0 });
    try {
      setUser(await api.upload<User>("/me/avatar", file, (progress) => setUploading({ previewUrl, progress }), "PUT"));
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      URL.revokeObjectURL(previewUrl);
      setUploading(null);
    }
  };

  const removeAvatar = async () => {
    setError("");
    setMessage("");
    try {
      setUser(await api.delete<User>("/me/avatar"));
    } catch (e) {
      setError(errorMessage(e));
    }
  };

  const saveName = async (event: FormEvent) => {
    event.preventDefault();
    if (name.trim() && (await patchProfile({ name: name.trim() }))) setMessage("Name saved.");
  };

  const savePassword = async (event: FormEvent) => {
    event.preventDefault();
    if (await patchProfile({ password: newPassword, current_password: currentPassword })) {
      setCurrentPassword("");
      setNewPassword("");
      setMessage("Password changed.");
      setIdentities(await api.get<Identities>("/me/identities").catch(() => identities));
    }
  };

  const unlink = async (provider: string) => {
    setAccountsError("");
    setAccountsMessage("");
    try {
      await api.delete(`/me/identities/${encodeURIComponent(provider)}`);
      setIdentities(await api.get<Identities>("/me/identities"));
      setAccountsMessage("Unlinked.");
    } catch (e) {
      setAccountsError(errorMessage(e));
    }
  };

  // Linking asks for the password first (see api.ts) and then leaves for the provider's sign-in page.
  const link = async (provider: string) => {
    setAccountsError("");
    setAccountsMessage("");
    try {
      const { url } = await api.post<{ url: string }>(`/me/identities/${encodeURIComponent(provider)}/link`, { next: window.location.pathname });
      window.location.assign(url);
    } catch (e) {
      setAccountsError(errorMessage(e));
    }
  };

  // An account that only signs in through a provider has no password to confirm.
  const hasPassword = identities?.has_password ?? true;

  return (
    <div className="stack">
      <h1>Profile</h1>
      <form className="row" onSubmit={saveName}>
        <input aria-label="Name" value={name} onChange={(e) => setName(e.target.value)} required />
        <button className="button">Save</button>
      </form>
      <p className="hint">{user.email}</p>

      {(accountsError || (identities && loginProviders.length > 0)) && (
        <fieldset id="linked-accounts">
          <legend>Linked accounts</legend>
          <p className="hint">Link a provider to sign in with it instead of your password.</p>
          {identities && loginProviders
            .filter((provider) => !identities.identities.some((identity) => identity.provider === provider.id && identity.is_current))
            .map((provider) => (
              <div
                key={provider.id}
                data-provider={provider.id}
                className={`linked-account ${provider.id === highlighted ? "highlighted" : ""}`}
                ref={provider.id === highlighted ? scrollIntoView : undefined}
              >
                <ProviderIcon id={provider.id} />
                <span className="linked-account-name">{provider.name}</span>
                <button className="button provider-button" aria-label={`Link ${provider.name}`} onClick={() => void link(provider.id)}>
                  Link
                </button>
              </div>
            ))}
          {identities?.identities.map((identity) => (
            <div key={identity.provider} className="linked-account" data-provider={identity.provider}>
              <ProviderIcon id={identity.provider} />
              <span className="linked-account-name">
                {identity.name}
                {identity.email && <span className="hint"> {identity.email}</span>}
              </span>
              <button className="button provider-button" aria-label={`Unlink ${identity.name}`} disabled={!identities.has_password} onClick={() => void unlink(identity.provider)}>
                Unlink
              </button>
            </div>
          ))}
          {identities && identities.identities.length > 0 && !identities.has_password && <p className="hint">Choose a password below before you unlink, or you could not log in any more.</p>}
          {identities && !identities.has_password && identities.identities.length > 0 && !identities.identities.some((identity) => identity.is_current && identity.can_confirm_identity) && (
            <p className="hint">GitHub cannot confirm your identity for sensitive changes. Use "Forgot password" on the login page to choose a first password, or ask an admin.</p>
          )}
          {accountsError && <p className="form-error">{accountsError}</p>}
          {accountsMessage && <p className="form-ok">{accountsMessage}</p>}
        </fieldset>
      )}

      <fieldset>
        <legend>Avatar</legend>
        <div className="row">
          <Avatar name={user.name} color={user.avatar_color} url={uploading?.previewUrl ?? user.avatar_url} size="lg" />
          <button className="button" disabled={uploading !== null} onClick={() => fileInput.current?.click()}>
            Change avatar
          </button>
          <input ref={fileInput} type="file" accept={AVATAR_TYPES.join(",")} hidden aria-label="Avatar picture" onChange={(e) => void chooseAvatar(e)} />
          {user.avatar_url && !uploading && (
            <button className="button" onClick={() => void removeAvatar()}>
              Remove
            </button>
          )}
          {uploading && <progress value={uploading.progress} max={1} aria-label="Uploading the avatar" />}
        </div>
        <p className="hint">PNG, JPEG, GIF or WebP (not animated), up to 5 MB. The picture is cropped to a square. Colour for the initials:</p>
        <div className="swatches">
          {AVATAR_COLORS.map((color) => (
            <button
              key={color}
              className={`swatch round ${user.avatar_color === color ? "selected" : ""}`}
              style={{ background: color }}
              aria-label={`Avatar colour ${color}`}
              onClick={() => patchProfile({ avatar_color: color })}
            />
          ))}
        </div>
      </fieldset>

      <form className="stack" onSubmit={savePassword}>
        <h2>{hasPassword ? "Change password" : "Choose a password"}</h2>
        {hasPassword && (
          <input type="password" aria-label="Current password" placeholder="Current password" autoComplete="current-password" value={currentPassword} onChange={(e) => setCurrentPassword(e.target.value)} required />
        )}
        <input type="password" aria-label="New password" placeholder="New password (8+ characters)" autoComplete="new-password" minLength={8} value={newPassword} onChange={(e) => setNewPassword(e.target.value)} required />
        <button className="button">{hasPassword ? "Change password" : "Choose password"}</button>
      </form>

      <SignOutEverywhereSection canUnlinkProviders={hasPassword && (identities?.identities.length ?? 0) > 0} />

      <StorageSection />

      <FormError message={error} />
      {message && <p className="form-ok">{message}</p>}
    </div>
  );
}
