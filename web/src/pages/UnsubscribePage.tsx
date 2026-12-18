import { useState, type FormEvent } from "react";
import { Link, useSearchParams } from "react-router";
import { api } from "../api";
import { FormError } from "../components/FormError";
import { Logo } from "../components/Logo";
import { useAction } from "../useAction";

const scopes = {
  copies: {
    path: "/notification-mail/unsubscribe",
    doneTitle: "Mail copies are off",
    done: "You get no more notifications by mail. You can turn them on again in your settings.",
    title: "Stop notification mails?",
    hint: "Lanes stops mailing you your notifications. Nothing else about your account changes.",
  },
  summary: {
    path: "/notification-mail/unsubscribe-summary",
    doneTitle: "The summary email is off",
    done: "You get no more summaries by mail. You can turn it on again in your settings.",
    title: "Stop the summary email?",
    hint: "Lanes stops mailing you the summary of your cards. Nothing else about your account changes, and the copies of your notifications stay as they are.",
  },
};

/**
 * The page the unsubscribe link of a mail leads to (/unsubscribe?token=...). It has a button
 * because opening the link must change nothing: mail scanners open links. The token is the only
 * authority, so no login is needed. The scope says which mail it is for: the links of the summary
 * email have scope=summary, the others (the mail copies) have none.
 */
export function UnsubscribePage() {
  const params = useSearchParams()[0];
  const token = params.get("token") ?? "";
  const scope = params.get("scope") === "summary" ? scopes.summary : scopes.copies;
  const { run, error, isBusy } = useAction();
  const [isDone, setIsDone] = useState(false);

  const submit = (event: FormEvent) => {
    event.preventDefault();
    void run(async () => {
      await api.post(`${scope.path}?token=${encodeURIComponent(token)}`);
      setIsDone(true);
    });
  };

  return (
    <main className="auth-page">
      <form className="auth-card" onSubmit={submit}>
        <Logo />
        {isDone ? (
          <div role="status">
            <h1>{scope.doneTitle}</h1>
            <p className="hint">{scope.done}</p>
          </div>
        ) : (
          <>
            <h1>{scope.title}</h1>
            <p className="hint">{scope.hint}</p>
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
