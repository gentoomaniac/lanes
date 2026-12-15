import { useState, type FormEvent } from "react";
import { api, errorMessage } from "../api";
import { useSession } from "../session";
import type { Theme, User } from "../types";
import { NotificationSettingsSection } from "../notifications/NotificationSettingsSection";
import { ApiTokensSection } from "./ApiTokensSection";
import { Avatar } from "./Avatar";
import { Dialog, DialogHeader } from "./Dialog";

export const AVATAR_COLORS = ["#0c66e4", "#1f845a", "#c9372c", "#a54800", "#6e5dc6", "#206a83", "#cd519d", "#505f79"];

const THEMES: { value: Theme; label: string }[] = [
  { value: "system", label: "Match system" },
  { value: "light", label: "Light" },
  { value: "dark", label: "Dark" },
];

export function ProfileDialog({ onClose }: { onClose: () => void }) {
  const { user, setUser } = useSession();
  const [name, setName] = useState(user?.name ?? "");
  const [currentPassword, setCurrentPassword] = useState("");
  const [newPassword, setNewPassword] = useState("");
  const [error, setError] = useState("");
  const [message, setMessage] = useState("");
  if (!user) return null;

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
    }
  };

  return (
    <Dialog title="Profile" onClose={onClose}>
      <DialogHeader title="Profile" onClose={onClose} />
      <div className="dialog-body stack">
        <form className="row" onSubmit={saveName}>
          <Avatar name={user.name} color={user.avatar_color} size="lg" />
          <input aria-label="Name" value={name} onChange={(e) => setName(e.target.value)} required />
          <button className="button">Save</button>
        </form>
        <p className="hint">{user.email}</p>

        <fieldset>
          <legend>Avatar colour</legend>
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
          <legend>Theme</legend>
          <div className="segmented">
            {THEMES.map(({ value, label }) => (
              <button key={value} className={user.theme === value ? "selected" : ""} onClick={() => patchProfile({ theme: value })}>
                {label}
              </button>
            ))}
          </div>
        </fieldset>

        <NotificationSettingsSection />

        <ApiTokensSection />

        <form className="stack" onSubmit={savePassword}>
          <h3>Change password</h3>
          <input type="password" aria-label="Current password" placeholder="Current password" autoComplete="current-password" value={currentPassword} onChange={(e) => setCurrentPassword(e.target.value)} required />
          <input type="password" aria-label="New password" placeholder="New password (8+ characters)" autoComplete="new-password" minLength={8} value={newPassword} onChange={(e) => setNewPassword(e.target.value)} required />
          <button className="button">Change password</button>
        </form>

        {error && <p className="form-error">{error}</p>}
        {message && <p className="form-ok">{message}</p>}
      </div>
    </Dialog>
  );
}
