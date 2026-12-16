import { useState, type FormEvent } from "react";
import { api, errorMessage } from "../api";
import { FormError } from "../components/FormError";
import { Logo } from "../components/Logo";
import { useSession } from "../session";
import type { User } from "../types";

/** Shown instead of the whole app while an admin-chosen password has not been replaced. */
export function ForcedPasswordChange() {
  const { setUser, logout } = useSession();
  const [currentPassword, setCurrentPassword] = useState("");
  const [newPassword, setNewPassword] = useState("");
  const [error, setError] = useState("");

  const submit = async (event: FormEvent) => {
    event.preventDefault();
    setError("");
    try {
      setUser(await api.patch<User>("/me", { password: newPassword, current_password: currentPassword }));
    } catch (e) {
      setError(errorMessage(e));
    }
  };

  return (
    <main className="auth-page">
      <form className="auth-card" onSubmit={submit}>
        <Logo />
        <h1>Choose a new password</h1>
        <p className="hint">An admin set your current password. Replace it with one only you know to continue.</p>
        <label>
          Current password
          <input type="password" value={currentPassword} onChange={(e) => setCurrentPassword(e.target.value)} autoComplete="current-password" required autoFocus />
        </label>
        <label>
          New password
          <input type="password" value={newPassword} onChange={(e) => setNewPassword(e.target.value)} autoComplete="new-password" minLength={8} required />
        </label>
        <p className="hint">At least 8 characters.</p>
        <FormError message={error} />
        <button className="button primary wide">Change password</button>
        <p className="auth-switch">
          <button type="button" className="link-button" onClick={() => void logout()}>
            Log out
          </button>
        </p>
      </form>
    </main>
  );
}
