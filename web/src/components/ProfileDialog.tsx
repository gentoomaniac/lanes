import { useEffect, useRef, useState, type ChangeEvent, type FormEvent } from "react";
import { api, errorMessage } from "../api";
import { isOfflineSavingOn, setOfflineSaving, syncWorker } from "../offlineSaving";
import { useRegistrationInfo } from "../registration";
import { useSession } from "../session";
import { parseTheme, DEFAULT_THEME } from "../theme/engine";
import { ThemeSection } from "../theme/ThemeSection";
import type { Identities, Theme, User } from "../types";
import { NotificationSettingsSection } from "../notifications/NotificationSettingsSection";
import { ApiTokensSection } from "./ApiTokensSection";
import { BotsSection } from "./BotsSection";
import { StorageSection } from "./StorageSection";
import { Avatar } from "./Avatar";
import { Dialog, DialogHeader } from "./Dialog";

const AVATAR_TYPES = ["image/png", "image/jpeg", "image/gif", "image/webp"];
const AVATAR_MAX_BYTES = 5 << 20;

export const AVATAR_COLORS = ["#5c5878", "#17714b", "#b92d26", "#a54800", "#7a4fb0", "#0f766e", "#cd519d", "#596273"];

const THEMES: { value: Theme; label: string }[] = [
  { value: "system", label: "Match system" },
  { value: "light", label: "Light" },
  { value: "dark", label: "Dark" },
];

export function ProfileDialog({ onClose }: { onClose: () => void }) {
  const { user, setUser, instanceColorTheme } = useSession();
  const [name, setName] = useState(user?.name ?? "");
  const [currentPassword, setCurrentPassword] = useState("");
  const [newPassword, setNewPassword] = useState("");
  const [error, setError] = useState("");
  const [message, setMessage] = useState("");
  // While a picture uploads, it is shown as the avatar already.
  const [uploading, setUploading] = useState<{ previewUrl: string; progress: number } | null>(null);
  const fileInput = useRef<HTMLInputElement>(null);
  const [isSavingOffline, setIsSavingOffline] = useState(isOfflineSavingOn);
  const [identities, setIdentities] = useState<Identities | null>(null);
  const loginProviders = useRegistrationInfo()?.login_providers ?? [];
  useEffect(() => {
    api.get<Identities>("/me/identities").then(setIdentities, () => {});
  }, []);
  if (!user) return null;

  const chooseOfflineSaving = (isOn: boolean) => {
    setError(setOfflineSaving(isOn) ? "" : "This device would not store the choice; it holds until the page is closed.");
    setIsSavingOffline(isOn);
    void syncWorker(user.id);
  };

  const patchProfile = async (patch: Record<string, string>) => {
    setError("");
    setMessage("");
    try {
      setUser(await api.patch<User>("/me", patch));
      return true;
    } catch (e) {
      setError(errorMessage(e));
      return false;
    }
  };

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
    <Dialog title="Profile" onClose={onClose}>
      <DialogHeader title="Profile" onClose={onClose} />
      <div className="dialog-body stack">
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

        <fieldset>
          <legend>Appearance</legend>
          <div className="segmented">
            {THEMES.map(({ value, label }) => (
              <button key={value} className={user.theme === value ? "selected" : ""} onClick={() => patchProfile({ theme: value })}>
                {label}
              </button>
            ))}
          </div>
        </fieldset>

        <ThemeSection user={user} instanceTheme={parseTheme(instanceColorTheme) ?? DEFAULT_THEME} save={(colorTheme) => patchProfile({ color_theme: colorTheme })} />

        <fieldset>
          <legend>Offline reading</legend>
          <label className="picker-row">
            <input type="checkbox" checked={isSavingOffline} onChange={(e) => chooseOfflineSaving(e.target.checked)} />
            Keep boards for offline reading on this device
          </label>
          <p className="hint">
            This device saves the boards and cards you open, so that you can read them without a connection, until you log out or after 30 days.
            Anyone who can use this browser profile can read them; leave it off on a shared computer.
          </p>
        </fieldset>

        <NotificationSettingsSection />

        <ApiTokensSection />

        <BotsSection />

        <StorageSection />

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
          </fieldset>
        )}

        <form className="stack" onSubmit={savePassword}>
          <h3>{hasPassword ? "Change password" : "Choose a password"}</h3>
          {hasPassword && (
            <input type="password" aria-label="Current password" placeholder="Current password" autoComplete="current-password" value={currentPassword} onChange={(e) => setCurrentPassword(e.target.value)} required />
          )}
          <input type="password" aria-label="New password" placeholder="New password (8+ characters)" autoComplete="new-password" minLength={8} value={newPassword} onChange={(e) => setNewPassword(e.target.value)} required />
          <button className="button">{hasPassword ? "Change password" : "Choose password"}</button>
        </form>

        {error && <p className="form-error">{error}</p>}
        {message && <p className="form-ok">{message}</p>}
      </div>
    </Dialog>
  );
}
