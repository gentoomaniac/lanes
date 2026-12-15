import { useEffect, useState, type FormEvent } from "react";
import { Link, Navigate, useLocation, useNavigate, useSearchParams } from "react-router";
import { api, errorMessage } from "../api";
import { Logo } from "../components/Logo";
import { syncWorker } from "../offlineSaving";
import { useRegistrationInfo } from "../registration";
import { useSession } from "../session";
import type { InviteInfo, User } from "../types";

/** Where to go after logging in: the page that asked for it, or the home page. */
function useReturnPath(): string {
  const state = useLocation().state as { from?: string } | null;
  return state?.from ?? "/";
}

export function AuthPage({ mode }: { mode: "login" | "register" }) {
  const { user, setUser, logoutNotice } = useSession();
  const navigate = useNavigate();
  const returnPath = useReturnPath();
  const [name, setName] = useState("");
  const [email, setEmail] = useState("");
  const [password, setPassword] = useState("");
  const [error, setError] = useState("");
  const [isBusy, setIsBusy] = useState(false);
  const registration = useRegistrationInfo();
  const inviteToken = useSearchParams()[0].get("invite") ?? "";
  const [invite, setInvite] = useState<InviteInfo | null>(null);
  useEffect(() => {
    if (inviteToken) api.get<InviteInfo>(`/invites/${encodeURIComponent(inviteToken)}`).then(setInvite, () => setInvite({ valid: false, team_name: null }));
  }, [inviteToken]);

  if (user) return <Navigate to={returnPath} replace />;

  const isRegister = mode === "register";
  const isInviteChecked = !inviteToken || invite !== null;
  const isInviteValid = invite?.valid ?? false;
  // Without a valid link the server only registers people in the open mode (or the first account).
  const isRegistrationClosed = registration !== null && !registration.is_first_account && registration.mode !== "open" && !(registration.mode === "invite" && isInviteValid);
  const submit = async (event: FormEvent) => {
    event.preventDefault();
    setIsBusy(true);
    setError("");
    try {
      const loggedIn = await api.post<User>(isRegister ? "/auth/register" : "/auth/login", isRegister ? { email, name, password, invite_token: isInviteValid ? inviteToken : undefined } : { email, password });
      // The worker drops what it saved for anyone else before the first board of this user is read.
      await syncWorker(loggedIn.id);
      // Reading /me through the worker saves it, so that the first offline start knows who this is.
      setUser(await api.get<User>("/me").catch(() => loggedIn));
      navigate(returnPath, { replace: true });
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setIsBusy(false);
    }
  };

  if (isRegister && (registration === null || !isInviteChecked)) return <p className="page-message">Loading…</p>;

  if (isRegister && isRegistrationClosed) {
    return (
      <main className="auth-page">
        <div className="auth-card">
          <Logo />
          <h1>Registration is not open</h1>
          {inviteToken && <p className="form-error">This invite link is invalid, expired or used up.</p>}
          <p>
            {registration?.mode === "invite"
              ? "New accounts need an invite link. Ask an admin or the admin of your team for one."
              : "Accounts are created by an admin. Ask the admin of this server for yours."}
          </p>
          <p className="auth-switch">
            <Link to="/login">Log in</Link>
          </p>
        </div>
      </main>
    );
  }

  const canRegister = registration === null || registration.is_first_account || registration.mode !== "admin";

  return (
    <main className="auth-page">
      <form className="auth-card" onSubmit={submit}>
        <Logo />
        <h1>{isRegister ? "Create your account" : "Log in to Lanes"}</h1>
        {isRegister && invite?.valid && invite.team_name && <p className="invite-banner">You are invited to join the team {invite.team_name}.</p>}
        {isRegister && inviteToken && !isInviteValid && <p className="form-error">This invite link is invalid, expired or used up.</p>}
        {isRegister && (
          <label>
            Name
            <input value={name} onChange={(e) => setName(e.target.value)} autoComplete="name" required autoFocus />
          </label>
        )}
        <label>
          Email
          <input type="email" value={email} onChange={(e) => setEmail(e.target.value)} autoComplete="email" required autoFocus={!isRegister} />
        </label>
        <label>
          Password
          <input
            type="password"
            value={password}
            onChange={(e) => setPassword(e.target.value)}
            autoComplete={isRegister ? "new-password" : "current-password"}
            minLength={isRegister ? 8 : undefined}
            required
          />
        </label>
        {isRegister && <p className="hint">At least 8 characters.</p>}
        {!isRegister && registration?.mail_enabled && (
          <p className="auth-switch">
            <Link to="/forgot-password">Forgot password?</Link>
          </p>
        )}
        {error && <p className="form-error">{error}</p>}
        {logoutNotice && <p className="form-error">{logoutNotice}</p>}
        <button className="button primary wide" disabled={isBusy}>
          {isRegister ? "Sign up" : "Log in"}
        </button>
        <p className="auth-switch">
          {isRegister ? (
            <>
              Already have an account? <Link to="/login" state={{ from: returnPath }}>Log in</Link>
            </>
          ) : canRegister ? (
            <>
              New here? <Link to="/register" state={{ from: returnPath }}>Create an account</Link>
            </>
          ) : null}
        </p>
      </form>
    </main>
  );
}
