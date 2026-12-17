import { useState, type FormEvent } from "react";
import { Link, useSearchParams } from "react-router";
import { api } from "../api";
import { FormError } from "../components/FormError";
import { Logo } from "../components/Logo";
import { useAction } from "../useAction";

/**
 * The page the unsubscribe link of a mail leads to (/unsubscribe?token=...). It has a button
 * because opening the link must change nothing: mail scanners open links. The token is the only
 * authority, so no login is needed.
 */
export function UnsubscribePage() {
  const token = useSearchParams()[0].get("token") ?? "";
  const { run, error, isBusy } = useAction();
  const [isDone, setIsDone] = useState(false);

  const submit = (event: FormEvent) => {
    event.preventDefault();
    void run(async () => {
      await api.post(`/notification-mail/unsubscribe?token=${encodeURIComponent(token)}`);
      setIsDone(true);
    });
  };

  return (
    <main className="auth-page">
      <form className="auth-card" onSubmit={submit}>
        <Logo />
        {isDone ? (
          <div role="status">
            <h1>Mail copies are off</h1>
            <p className="hint">You get no more notifications by mail. You can turn them on again in your settings.</p>
          </div>
        ) : (
          <>
            <h1>Stop notification mails?</h1>
            <p className="hint">Lanes stops mailing you your notifications. Nothing else about your account changes.</p>
            <FormError message={error} />
            <button className="button primary wide" disabled={!token || isBusy}>
              Stop the mails
            </button>
          </>
        )}
        <p className="auth-switch">
          <Link to="/">Open Lanes</Link>
        </p>
      </form>
    </main>
  );
}
