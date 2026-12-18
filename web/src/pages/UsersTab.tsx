import { useMemo, useState, type FormEvent } from "react";
import { api } from "../api";
import { Avatar } from "../components/Avatar";
import { useConfirm } from "../components/Confirm";
import { FormError } from "../components/FormError";
import { InviteLinks } from "../components/InviteLinks";
import { formatBytes } from "../formatBytes";
import { useRegistrationInfo } from "../registration";
import { useSession } from "../session";
import type { AdminUser, Team } from "../types";
import { useAction } from "../useAction";
import { useLoad } from "../useLoad";
import { inactiveFor, sortUsers, type UserSortKey } from "../userList";

/** The storage a user uses and their own limit; an empty field follows the server setting. */
function StorageLimitForm({ target, onSave }: { target: AdminUser; onSave: (limitMB: number | null) => Promise<boolean> }) {
  const [value, setValue] = useState(target.storage_limit_mb === null ? "" : String(target.storage_limit_mb));
  const isChanged = value !== (target.storage_limit_mb === null ? "" : String(target.storage_limit_mb));
  return (
    <form
      className="row"
      onSubmit={(event) => {
        event.preventDefault();
        void onSave(value === "" ? null : Number(value));
      }}
    >
      <span className="hint">{formatBytes(target.storage_used_bytes)} used</span>
      <input
        type="number"
        min={0}
        aria-label={`Storage limit of ${target.name} in MiB`}
        placeholder="server setting"
        title="Limit in MiB; 0 is unlimited, empty follows the server setting"
        value={value}
        onChange={(e) => setValue(e.target.value)}
        style={{ width: "9em" }}
      />
      <span className="hint">MiB</span>
      <button className="button" disabled={!isChanged}>
        Set limit
      </button>
    </form>
  );
}

export function UsersTab() {
  const { user: me } = useSession();
  const confirm = useConfirm();
  const { data: users, error: loadError, reload } = useLoad<AdminUser[]>("/admin/users", []);
  // The invite links offer the whole server or one of the admin's own teams.
  const { data: teams } = useLoad<Team[]>("/teams", []);
  const { run, error: actionError } = useAction(reload);
  const error = actionError || loadError;
  const [name, setName] = useState("");
  const [email, setEmail] = useState("");
  const [password, setPassword] = useState("");
  const [resettingId, setResettingId] = useState<string | null>(null);
  const [resetPassword, setResetPassword] = useState("");
  const [notice, setNotice] = useState("");
  const [sortKey, setSortKey] = useState<UserSortKey>("name");
  const [descending, setDescending] = useState(false);
  const [inactiveDays, setInactiveDays] = useState("");
  // With email on, a reset sends the user a link instead of an admin-chosen password.
  const canMail = useRegistrationInfo()?.mail_enabled ?? false;

  const shownUsers = useMemo(
    () => inactiveFor(sortUsers(users, sortKey, descending), Number(inactiveDays), Date.now()),
    [users, sortKey, descending, inactiveDays],
  );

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

  const turnOffTwoFactor = async (target: AdminUser) => {
    const isConfirmed = await confirm({
      title: "Turn off two-step verification?",
      message: `${target.name} will log in with the password alone, and their recovery codes stop working. They are mailed about it. Do this only for someone who lost their authenticator and their recovery codes.`,
      confirmLabel: "Turn off",
      danger: true,
    });
    if (isConfirmed) await run(() => api.delete(`/admin/users/${target.id}/two-factor`));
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
      <FormError message={error} />
      {notice && <p className="hint">{notice}</p>}

      <h2>Invite links</h2>
      <p className="hint">Links for the whole server, or for one of your teams (the new user joins it).</p>
      <InviteLinks teams={teams} />

      <h2>
        Users ({shownUsers.length === users.length ? users.length : `${shownUsers.length} of ${users.length}`})
      </h2>
      <div className="row">
        <label>
          Sort by{" "}
          <select value={sortKey} onChange={(e) => setSortKey(e.target.value as UserSortKey)}>
            <option value="name">name</option>
            <option value="last_login">last login</option>
            <option value="last_active">last active</option>
          </select>
        </label>
        <button className="button" onClick={() => setDescending(!descending)}>
          {descending ? "Descending" : "Ascending"}
        </button>
        <label>
          Inactive for more than{" "}
          <input
            type="number"
            min={1}
            value={inactiveDays}
            onChange={(e) => setInactiveDays(e.target.value)}
            placeholder="any number of"
            style={{ width: "6em" }}
          />{" "}
          days
        </label>
      </div>
      <ul className="member-list">
        {shownUsers.map((target) => (
          <li key={target.id} className="user-row">
            <div className="row">
              <Avatar name={target.name} color={target.avatar_color} url={target.avatar_url} bot={target.bot} />
              <span className="member-name">
                {target.name}
                {target.id === me?.id && " (you)"}
                {target.is_bot ? (
                  <span className="hint">
                    {" "}
                    owned by {target.bot_owner}
                    {target.last_active_at && `, last active ${new Date(target.last_active_at).toLocaleDateString()}`}
                  </span>
                ) : (
                  <>
                    <span className="hint"> {target.email}</span>
                    <span className="hint">
                      {" "}
                      {target.last_login_at ? `last login ${new Date(target.last_login_at).toLocaleDateString()}` : "never logged in"}
                      {target.last_active_at && `, last active ${new Date(target.last_active_at).toLocaleDateString()}`}
                    </span>
                  </>
                )}
              </span>
              {target.is_bot && <span className="role-badge">bot</span>}
              {target.is_admin && <span className="role-badge">{target.admin_via_sso ? "admin via SSO" : "admin"}</span>}
              {target.two_factor_enabled && <span className="role-badge">two-step</span>}
              {target.deactivated && <span className="role-badge status-revoked">deactivated</span>}
              {target.must_change_password && <span className="role-badge">password change pending</span>}
            </div>
            <div className="row user-actions">
              {target.avatar_url && (
                <button className="button" onClick={() => void run(() => api.delete(`/admin/users/${target.id}/avatar`))}>
                  Remove avatar
                </button>
              )}
              {!target.is_bot && !me?.is_admin_via_sso && (
                <button className="button" onClick={() => void run(() => api.patch(`/admin/users/${target.id}`, { is_admin: !target.is_admin }))}>
                  {target.is_admin ? "Remove admin" : "Make admin"}
                </button>
              )}
              <button
                className="button"
                disabled={!!me?.is_admin_via_sso && target.is_admin && target.id !== me.id}
                title={me?.is_admin_via_sso && target.is_admin ? "Only a local admin can deactivate or reactivate another admin" : undefined}
                onClick={() => void run(() => api.patch(`/admin/users/${target.id}`, { deactivated: !target.deactivated }))}
              >
                {target.is_bot ? (target.deactivated ? "Enable" : "Disable") : target.deactivated ? "Reactivate" : "Deactivate"}
              </button>
              {target.two_factor_enabled && target.id !== me?.id && (
                <button
                  className="button"
                  disabled={!!me?.is_admin_via_sso}
                  title={me?.is_admin_via_sso ? "Only a local admin can turn off the two-step verification of another person" : undefined}
                  onClick={() => void turnOffTwoFactor(target)}
                >
                  Turn off two-step
                </button>
              )}
              {!target.is_bot && (!me?.is_admin_via_sso || target.id === me.id) && (
                <button
                  className="button"
                  onClick={() => (canMail ? void sendResetLink(target) : setResettingId(resettingId === target.id ? null : target.id))}
                >
                  {canMail ? "Send reset link" : "Reset password"}
                </button>
              )}
            </div>
            <StorageLimitForm key={`${target.id}-${target.storage_limit_mb}`} target={target} onSave={(limit) => run(() => api.patch(`/admin/users/${target.id}`, { storage_limit_mb: limit }))} />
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
