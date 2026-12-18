import { useEffect, useState, type FormEvent } from "react";
import { Link, Navigate, useLocation, useNavigate, useSearchParams } from "react-router";
import { api, errorMessage } from "../api";
import { Logo } from "../components/Logo";
import { LoginCodeForm } from "./LoginCodeForm";
import { ProviderIcon } from "../components/ProviderIcon";
import { needsSecondStep, type TwoFactorRequired } from "../loginStep";
import { syncWorker } from "../offlineSaving";
import { announceRecoveryCodeUse } from "../recoveryNotice";
import { useRegistrationInfo } from "../registration";
import { useSession } from "../session";
import type { InviteInfo, User } from "../types";

/** Where to go after logging in: the page that asked for it, or the home page. */
function useReturnPath(): string {
  const state = useLocation().state as { from?: string } | null;
  return state?.from ?? "/";
}

const OIDC_ERRORS: Record<string, string> = {
  failed: "Signing in with the provider did not work. Try again.",
  unavailable: "Single sign-on is not available right now.",
  limited: "Too many sign-in attempts from this address, try again later.",
  closed: "There is no account for you here, and new accounts are not open to you. Ask an admin or use an invite link.",
  deactivated: "This account is deactivated.",
  link_required: "An account with this email already exists here. Log in with its password; then you can link {provider} in your profile.",
  already_linked: "That provider account is linked to another user already.",
  unverified: "The provider did not confirm your email address, so it cannot be matched to an account.",
  first_account: "The first account of this server has to be created with an email and a password.",
  link_needs_code: "An account with this email exists, and it has two-step verification on. Sign in the way you did before, then link this provider in your profile; that asks for a code.",
};

export function AuthPage({ mode }: { mode: "login" | "register" }) {
  const { user, setUser, logoutNotice } = useSession();
  const navigate = useNavigate();
  const returnPath = useReturnPath();
  const [name, setName] = useState("");
  const [email, setEmail] = useState("");
  const [password, setPassword] = useState("");
  const [error, setError] = useState("");
  const [isBusy, setIsBusy] = useState(false);
  // After the right password of an account with two-step on, the page asks for the code.
  const [isCodeStep, setIsCodeStep] = useState(false);
  const registration = useRegistrationInfo();
  const searchParams = useSearchParams()[0];
  const inviteToken = searchParams.get("invite") ?? "";
  const providers = registration?.login_providers ?? [];
  // After a refused provider login the person logs in with the password and is taken to the Link button of that provider.
  const providerToLink = searchParams.get("oidc_error") === "link_required" ? providers.find((provider) => provider.id === searchParams.get("oidc_provider")) : undefined;
  const providerError = (OIDC_ERRORS[searchParams.get("oidc_error") ?? ""] ?? "").replace("{provider}", providerToLink?.name ?? "this provider");
  const afterLogin = providerToLink ? `/settings/profile?link=${encodeURIComponent(providerToLink.id)}#linked-accounts` : returnPath;
  const [invite, setInvite] = useState<InviteInfo | null>(null);
  useEffect(() => {
    if (inviteToken) api.get<InviteInfo>(`/invites/${encodeURIComponent(inviteToken)}`).then(setInvite, () => setInvite({ valid: false, team_name: null }));
  }, [inviteToken]);

  if (user) return <Navigate to={afterLogin} replace />;

  const isRegister = mode === "register";
  const isInviteChecked = !inviteToken || invite !== null;
  const isInviteValid = invite?.valid ?? false;
  // Without a valid link the server only registers people in the open mode (or the first account).
  const isRegistrationClosed = registration !== null && !registration.is_first_account && registration.mode !== "open" && !(registration.mode === "invite" && isInviteValid);
  // The worker drops what it saved for anyone else before the first board of this user is read.
  const finishLogin = async (loggedIn: User & { recovery_codes_left?: number }) => {
    if (loggedIn.recovery_codes_left !== undefined) announceRecoveryCodeUse(loggedIn.recovery_codes_left);
    await syncWorker(loggedIn.id);
    // Reading /me through the worker saves it, so that the first offline start knows who this is.
    setUser(await api.get<User>("/me").catch(() => loggedIn));
    navigate(afterLogin, { replace: true });
  };
  const submit = async (event: FormEvent) => {
    event.preventDefault();
    setIsBusy(true);
    setError("");
    try {
      const answer = await api.post<User | TwoFactorRequired>(isRegister ? "/auth/register" : "/auth/login", isRegister ? { email, name, password, invite_token: isInviteValid ? inviteToken : undefined } : { email, password });
      if (needsSecondStep(answer)) setIsCodeStep(true);
      else await finishLogin(answer);
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setIsBusy(false);
    }
  };

  if (isCodeStep) {
    return (
      <LoginCodeForm
        onLoggedIn={finishLogin}
        onBack={(message) => {
          setIsCodeStep(false);
          setPassword("");
          setError(message ?? "");
        }}
      />
    );
  }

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
        {providers.length > 0 && (
          <>
            <div className="provider-row">
              {providers.map((provider) => {
                const label = `${isRegister ? "Sign up" : "Sign in"} with ${provider.name}`;
                const query = new URLSearchParams({ provider: provider.id, next: returnPath, ...(isInviteValid ? { invite: inviteToken } : {}) });
                return (
                  <a key={provider.id} className="button provider-button" href={`/api/auth/oidc/start?${query}`} aria-label={label} title={label}>
                    <ProviderIcon id={provider.id} />
                    {providers.length === 1 && <span>{label}</span>}
                  </a>
                );
              })}
            </div>
            <div className="auth-divider" aria-hidden="true">
              or
            </div>
          </>
        )}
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
        {(error || providerError) && <p className="form-error">{error || providerError}</p>}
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
