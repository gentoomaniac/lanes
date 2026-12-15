import { useState, type FormEvent } from "react";
import { Link, useNavigate, useSearchParams } from "react-router";
import { api, errorMessage } from "../api";
import { Logo } from "../components/Logo";

/** Asks for a reset link by mail. The server answers the same for every address. */
export function ForgotPasswordPage() {
  const [email, setEmail] = useState("");
  const [message, setMessage] = useState("");
  const [error, setError] = useState("");

  const submit = async (event: FormEvent) => {
    event.preventDefault();
    setError("");
    try {
      const answer = await api.post<{ status: string }>("/auth/forgot", { email });
      setMessage(answer.status);
    } catch (e) {
      setError(errorMessage(e));
    }
  };

  return (
    <main className="auth-page">
      <form className="auth-card" onSubmit={submit}>
        <Logo />
        <h1>Forgot your password?</h1>
        <p className="hint">Enter your email address and we send you a link to choose a new password.</p>
        <label>
          Email
          <input type="email" value={email} onChange={(e) => setEmail(e.target.value)} autoComplete="email" required autoFocus />
        </label>
        {message && <p className="hint">{message}</p>}
        {error && <p className="form-error">{error}</p>}
        <button className="button primary wide" disabled={Boolean(message)}>
          Send reset link
        </button>
        <p className="auth-switch">
          <Link to="/login">Back to login</Link>
        </p>
      </form>
    </main>
  );
}

/** Chooses a new password with the token of the link in the mail (/reset-password?token=...). */
export function ResetPasswordPage() {
  const token = useSearchParams()[0].get("token") ?? "";
  const navigate = useNavigate();
  const [password, setPassword] = useState("");
  const [error, setError] = useState("");

  const submit = async (event: FormEvent) => {
    event.preventDefault();
    setError("");
    try {
      await api.post("/auth/reset", { token, password });
      navigate("/login", { replace: true });
    } catch (e) {
      setError(errorMessage(e));
    }
  };

  return (
    <main className="auth-page">
      <form className="auth-card" onSubmit={submit}>
        <Logo />
        <h1>Choose a new password</h1>
        <label>
          New password
          <input type="password" value={password} onChange={(e) => setPassword(e.target.value)} autoComplete="new-password" minLength={8} required autoFocus />
        </label>
        <p className="hint">At least 8 characters. You are logged out everywhere and log in again with it.</p>
        {error && <p className="form-error">{error}</p>}
        <button className="button primary wide" disabled={!token}>
          Change password
        </button>
        <p className="auth-switch">
          <Link to="/login">Back to login</Link>
        </p>
      </form>
    </main>
  );
}
