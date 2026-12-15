import { useCallback, useEffect, useState, type FormEvent } from "react";
import { api, errorMessage } from "../api";
import { Avatar } from "../components/Avatar";
import { useRegistrationInfo } from "../registration";
import { useSession } from "../session";
import type { AdminUser } from "../types";

export function UsersTab() {
  const { user: me } = useSession();
  const [users, setUsers] = useState<AdminUser[]>([]);
  const [error, setError] = useState("");
  const [name, setName] = useState("");
  const [email, setEmail] = useState("");
  const [password, setPassword] = useState("");
  const [resettingId, setResettingId] = useState<string | null>(null);
  const [resetPassword, setResetPassword] = useState("");
  const [notice, setNotice] = useState("");
  // With email on, a reset sends the user a link instead of an admin-chosen password.
  const canMail = useRegistrationInfo()?.mail_enabled ?? false;

  const load = useCallback(() => {
    api.get<AdminUser[]>("/admin/users").then(setUsers, (e) => setError(errorMessage(e)));
  }, []);
  useEffect(load, [load]);

  const run = async (action: () => Promise<unknown>) => {
    setError("");
    try {
      await action();
      load();
      return true;
    } catch (e) {
      setError(errorMessage(e));
      return false;
    }
  };

  const create = async (event: FormEvent) => {
    event.preventDefault();
    if (await run(() => api.post("/admin/users", { name, email, password }))) {
      setName("");
      setEmail("");
      setPassword("");
    }
  };

  const sendResetLink = async (target: AdminUser) => {
    setNotice("");
    if (await run(() => api.post(`/admin/users/${target.id}/reset-link`))) setNotice(`A reset link was sent to ${target.email}.`);
  };

  const reset = async (event: FormEvent, target: AdminUser) => {
    event.preventDefault();
    if (await run(() => api.patch(`/admin/users/${target.id}`, { password: resetPassword }))) {
      setResettingId(null);
      setResetPassword("");
    }
  };

  return (
    <section className="admin-section stack">
      <h2>Create a user</h2>
      <form className="invite-form" onSubmit={create}>
        <label>
          Name
          <input value={name} onChange={(e) => setName(e.target.value)} required />
        </label>
        <label>
          Email
          <input type="email" value={email} onChange={(e) => setEmail(e.target.value)} required />
        </label>
        <label>
          Initial password
          <input type="text" value={password} onChange={(e) => setPassword(e.target.value)} minLength={8} autoComplete="off" required />
        </label>
        <button className="button primary">Create user</button>
      </form>
      <p className="hint">The user has to choose a new password at the first login.</p>
      {error && <p className="form-error">{error}</p>}
      {notice && <p className="hint">{notice}</p>}

      <h2>Users ({users.length})</h2>
      <ul className="member-list">
        {users.map((target) => (
          <li key={target.id} className="user-row">
            <div className="row">
              <Avatar name={target.name} color={target.avatar_color} url={target.avatar_url} />
              <span className="member-name">
                {target.name}
                {target.id === me?.id && " (you)"}
                <span className="hint"> {target.email}</span>
                <span className="hint">
                  {" "}
                  {target.last_login_at ? `last login ${new Date(target.last_login_at).toLocaleDateString()}` : "never logged in"}
                </span>
              </span>
              {target.is_admin && <span className="role-badge">admin</span>}
              {target.deactivated && <span className="role-badge status-revoked">deactivated</span>}
              {target.must_change_password && <span className="role-badge">password change pending</span>}
            </div>
            <div className="row user-actions">
              {target.avatar_url && (
                <button className="button" onClick={() => void run(() => api.delete(`/admin/users/${target.id}/avatar`))}>
                  Remove avatar
                </button>
              )}
              <button className="button" onClick={() => void run(() => api.patch(`/admin/users/${target.id}`, { is_admin: !target.is_admin }))}>
                {target.is_admin ? "Remove admin" : "Make admin"}
              </button>
              <button className="button" onClick={() => void run(() => api.patch(`/admin/users/${target.id}`, { deactivated: !target.deactivated }))}>
                {target.deactivated ? "Reactivate" : "Deactivate"}
              </button>
              <button
                className="button"
                onClick={() => (canMail ? void sendResetLink(target) : setResettingId(resettingId === target.id ? null : target.id))}
              >
                {canMail ? "Send reset link" : "Reset password"}
              </button>
            </div>
            {resettingId === target.id && (
              <form className="row" onSubmit={(event) => void reset(event, target)}>
                <input
                  type="text"
                  aria-label={`New password for ${target.name}`}
                  placeholder="Temporary password (8+ characters)"
                  value={resetPassword}
                  onChange={(e) => setResetPassword(e.target.value)}
                  minLength={8}
                  autoComplete="off"
                  required
                  autoFocus
                />
                <button className="button primary">Reset</button>
              </form>
            )}
          </li>
        ))}
      </ul>
    </section>
  );
}
