import { useState, type FormEvent } from "react";
import { Link, Navigate, useLocation, useNavigate } from "react-router";
import { api, errorMessage } from "../api";
import { Logo } from "../components/Logo";
import { useSession } from "../session";
import type { User } from "../types";

/** Where to go after logging in: the page that asked for it, or the home page. */
function useReturnPath(): string {
  const state = useLocation().state as { from?: string } | null;
  return state?.from ?? "/";
}

export function AuthPage({ mode }: { mode: "login" | "register" }) {
  const { user, setUser } = useSession();
  const navigate = useNavigate();
  const returnPath = useReturnPath();
  const [name, setName] = useState("");
  const [email, setEmail] = useState("");
  const [password, setPassword] = useState("");
  const [error, setError] = useState("");
  const [isBusy, setIsBusy] = useState(false);

  if (user) return <Navigate to={returnPath} replace />;

  const isRegister = mode === "register";
  const submit = async (event: FormEvent) => {
    event.preventDefault();
    setIsBusy(true);
    setError("");
    try {
      const loggedIn = await api.post<User>(isRegister ? "/auth/register" : "/auth/login", isRegister ? { email, name, password } : { email, password });
      setUser(loggedIn);
      navigate(returnPath, { replace: true });
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setIsBusy(false);
    }
  };

  return (
    <main className="auth-page">
      <form className="auth-card" onSubmit={submit}>
        <Logo />
        <h1>{isRegister ? "Create your account" : "Log in to Lanes"}</h1>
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
        {error && <p className="form-error">{error}</p>}
        <button className="button primary wide" disabled={isBusy}>
          {isRegister ? "Sign up" : "Log in"}
        </button>
        <p className="auth-switch">
          {isRegister ? (
            <>
              Already have an account? <Link to="/login" state={{ from: returnPath }}>Log in</Link>
            </>
          ) : (
            <>
              New here? <Link to="/register" state={{ from: returnPath }}>Create an account</Link>
            </>
          )}
        </p>
      </form>
    </main>
  );
}
