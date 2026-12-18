import { useState, type FormEvent } from "react";
import { api, errorMessage } from "../api";
import { ApiError } from "../httpResult";
import { Logo } from "../components/Logo";
import { SIGN_IN_AGAIN, type TwoFactorLoginAnswer } from "../loginStep";

const SIGN_IN_ENDED_MESSAGE = "Your sign-in ended: it timed out, or there were too many wrong codes. Log in again.";

interface Props {
  /** The code was right: the server made the session. */
  onLoggedIn: (answer: TwoFactorLoginAnswer) => Promise<void>;
  /** The password is needed again: the person asked for it, or the server ended the challenge (message says why). */
  onBack: (message?: string) => void;
}

/** The second step of a password login: the code of the authenticator app, or a recovery code. */
export function LoginCodeForm({ onLoggedIn, onBack }: Props) {
  const [code, setCode] = useState("");
  const [isRecoveryCode, setIsRecoveryCode] = useState(false);
  const [error, setError] = useState("");
  const [isBusy, setIsBusy] = useState(false);

  const submit = async (event: FormEvent) => {
    event.preventDefault();
    setIsBusy(true);
    setError("");
    try {
      await onLoggedIn(await api.post<TwoFactorLoginAnswer>("/auth/two-factor", { code }));
    } catch (e) {
      if (e instanceof ApiError && e.code === SIGN_IN_AGAIN) onBack(SIGN_IN_ENDED_MESSAGE);
      else setError(errorMessage(e));
      setIsBusy(false);
    }
  };

  return (
    <main className="auth-page">
      <form className="auth-card" onSubmit={submit}>
        <Logo />
        <h1>Two-step verification</h1>
        <label>
          {isRecoveryCode ? "Recovery code" : "Enter the code from your authenticator app"}
          {isRecoveryCode ? (
            <input key="recovery" value={code} onChange={(e) => setCode(e.target.value)} autoComplete="off" autoCapitalize="characters" spellCheck={false} maxLength={40} required autoFocus />
          ) : (
            <input key="app" value={code} onChange={(e) => setCode(e.target.value)} autoComplete="one-time-code" inputMode="numeric" pattern="[0-9 ]*" maxLength={7} required autoFocus />
          )}
        </label>
        {error && <p className="form-error">{error}</p>}
        <button className="button primary wide" disabled={isBusy}>
          Sign in
        </button>
        <p className="auth-switch">
          <button
            type="button"
            className="link-button"
            onClick={() => {
              setIsRecoveryCode(!isRecoveryCode);
              setCode("");
              setError("");
            }}
          >
            {isRecoveryCode ? "Use the code from the app" : "Use a recovery code"}
          </button>
        </p>
        <p className="auth-switch">
          <button type="button" className="link-button" onClick={() => onBack()}>
            Back
          </button>
        </p>
      </form>
    </main>
  );
}
