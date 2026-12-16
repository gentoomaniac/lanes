import { useEffect, useRef, useState, type ChangeEvent, type FormEvent } from "react";
import { api, errorMessage } from "../../api";
import { Avatar } from "../../components/Avatar";
import { StorageSection } from "../../components/StorageSection";
import { useRegistrationInfo } from "../../registration";
import { useSession } from "../../session";
import type { Identities, User } from "../../types";
import { useProfilePatch } from "./useProfilePatch";

const AVATAR_TYPES = ["image/png", "image/jpeg", "image/gif", "image/webp"];
const AVATAR_MAX_BYTES = 5 << 20;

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
  const loginProviders = useRegistrationInfo()?.login_providers ?? [];
  useEffect(() => {
    api.get<Identities>("/me/identities").then(setIdentities, () => {});
  }, []);
  if (!user) return null;

  const chooseAvatar = async (event: ChangeEvent<HTMLInputElement>) => {
    const file = event.target.files?.[0];
    event.target.value = "";
    if (!file) return;
    setError("");
    setMessage("");
    if (!AVATAR_TYPES.includes(file.type)) return setError("The picture must be a PNG, JPEG, GIF or WebP image.");
    if (file.size > AVATAR_MAX_BYTES) return setError("The picture is larger than 5 MB.");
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
    setError("");
    setMessage("");
    try {
      await api.delete(`/me/identities/${encodeURIComponent(provider)}`);
      setIdentities(await api.get<Identities>("/me/identities"));
      setMessage("Unlinked.");
    } catch (e) {
      setError(errorMessage(e));
    }
  };

  // Linking asks for the password first (see api.ts) and then leaves for the provider's sign-in page.
  const link = async (provider: string) => {
    setError("");
    setMessage("");
    try {
      const { url } = await api.post<{ url: string }>(`/me/identities/${encodeURIComponent(provider)}/link`, { next: window.location.pathname });
      window.location.assign(url);
    } catch (e) {
      setError(errorMessage(e));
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

      {identities && loginProviders.length > 0 && (
        <fieldset>
          <legend>Linked accounts</legend>
          {loginProviders
            .filter((provider) => !identities.identities.some((identity) => identity.provider === provider.id && identity.is_current))
            .map((provider) => (
              <div key={provider.id} className="row">
                <span>{provider.name}</span>
                <button className="button" onClick={() => void link(provider.id)}>
                  Link
                </button>
              </div>
            ))}
          {identities.identities.map((identity) => (
            <div key={identity.provider} className="row">
              <span>
                {identity.name}
                {identity.email && <span className="hint"> {identity.email}</span>}
              </span>
              <button className="button" disabled={!identities.has_password} onClick={() => void unlink(identity.provider)}>
                Unlink
              </button>
            </div>
          ))}
          {identities.identities.length > 0 && !identities.has_password && <p className="hint">Choose a password below before you unlink, or you could not log in any more.</p>}
          {!identities.has_password && identities.identities.length > 0 && !identities.identities.some((identity) => identity.is_current && identity.can_confirm_identity) && (
            <p className="hint">GitHub cannot confirm your identity for sensitive changes. Use "Forgot password" on the login page to choose a first password, or ask an admin.</p>
          )}
        </fieldset>
      )}

      <form className="stack" onSubmit={savePassword}>
        <h2>{hasPassword ? "Change password" : "Choose a password"}</h2>
        {hasPassword && (
          <input type="password" aria-label="Current password" placeholder="Current password" autoComplete="current-password" value={currentPassword} onChange={(e) => setCurrentPassword(e.target.value)} required />
        )}
        <input type="password" aria-label="New password" placeholder="New password (8+ characters)" autoComplete="new-password" minLength={8} value={newPassword} onChange={(e) => setNewPassword(e.target.value)} required />
        <button className="button">{hasPassword ? "Change password" : "Choose password"}</button>
      </form>

      <StorageSection />

      {error && <p className="form-error">{error}</p>}
      {message && <p className="form-ok">{message}</p>}
    </div>
  );
}
