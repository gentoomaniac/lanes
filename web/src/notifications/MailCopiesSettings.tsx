import { useEffect, useRef, useState } from "react";
import { useSearchParams } from "react-router";
import { api } from "../api";
import { FormError } from "../components/FormError";
import { useSession } from "../session";
import { useAction } from "../useAction";
import { CONFIRM_PARAM, completeConfirmation, confirmationNotice, confirmPurpose, DIGEST_MINUTES, FOR_PARAM, isConfirmationSent, mailCopyState, turnOnPatch } from "./mailCopiesLogic";
import type { NotificationSettings } from "./types";

const KINDS: { key: "mail_mentions" | "mail_added" | "mail_due_soon" | "mail_card_updates"; label: string }[] = [
  { key: "mail_mentions", label: "Mentions" },
  { key: "mail_added", label: "Added to a card, board or team" },
  { key: "mail_due_soon", label: "Cards that are due soon" },
  { key: "mail_card_updates", label: "Changes to cards and boards I watch" },
];

interface Props {
  settings: NotificationSettings | null;
  /** Called with the settings the server answered with. */
  onSaved: (settings: NotificationSettings) => void;
}

const save = (patch: Partial<NotificationSettings>) => api.patch<NotificationSettings>("/me/notification-settings", patch);

/** The "Mail copies" block of the Notifications fieldset; also where the link of the confirmation mail leads. */
export function MailCopiesSettings({ settings, onSaved }: Props) {
  const { user } = useSession();
  const [params, setParams] = useSearchParams();
  const { run, error, isBusy } = useAction();
  const [notice, setNotice] = useState("");
  const token = params.get(CONFIRM_PARAM);
  const purpose = confirmPurpose(params.get(FOR_PARAM));
  const usedToken = useRef("");

  // The token works once, so a second run of the effect (React's development checks) must not use it again.
  useEffect(() => {
    if (!token || usedToken.current === token) return;
    usedToken.current = token;
    void run(async () => {
      const outcome = await completeConfirmation(token, {
        confirm: (confirmed) => api.post<void>("/me/notification-mail/confirm", { token: confirmed }),
        turnOn: () => save(turnOnPatch(purpose)),
      });
      setParams((current) => {
        const rest = new URLSearchParams(current);
        rest.delete(CONFIRM_PARAM);
        rest.delete(FOR_PARAM);
        return rest;
      }, { replace: true });
      if (outcome.kind === "failed") throw outcome.error;
      if (outcome.kind === "on") {
        onSaved(outcome.settings);
        setNotice(confirmationNotice(purpose, true));
        return;
      }
      onSaved(await api.get<NotificationSettings>("/me/notification-settings"));
      setNotice(confirmationNotice(purpose, false));
    });
    // oxlint-disable-next-line react-hooks/exhaustive-deps -- run and onSaved are new on every render; the token decides when this runs
  }, [token]);

  if (!settings || !user) return null;
  const state = mailCopyState(settings);
  if (state === "unavailable") return null;

  const change = (patch: Partial<NotificationSettings>) =>
    run(async () => {
      setNotice("");
      try {
        onSaved(await save(patch));
      } catch (e) {
        if (!patch.mail_notifications || !isConfirmationSent(e)) throw e;
        setNotice(`We mailed a confirmation link to ${user.email}. Open it in this browser to turn mail copies on.`);
      }
    });

  return (
    <div className="stack" id="mail-copies-settings">
      <h3>Mail copies</h3>
      <p className="hint">
        Get the notifications you have not read as one mail, a few minutes after the first of them. What you read before is not mailed. Chat messages are never mailed, mentions in chat
        are.
      </p>
      <label className="picker-row">
        <input type="checkbox" checked={settings.mail_notifications} disabled={isBusy} onChange={(event) => void change({ mail_notifications: event.target.checked })} /> Send me my notifications by
        mail
      </label>
      {state === "on" && <p className="hint">The mails go to {user.email}. Each one has a link that turns them off.</p>}
      {state === "unconfirmed" && <p className="hint">Turning this on first mails a link to {user.email}; the copies start once you opened it.</p>}
      {state === "refused" && <p className="form-error">The mail server refused {user.email}, so mail copies were turned off. Turn them on to try again.</p>}
      {notice && <p className="hint" role="status">{notice}</p>}
      {KINDS.map(({ key, label }) => (
        <label key={key} className="picker-row">
          <input type="checkbox" checked={settings[key]} disabled={isBusy} onChange={(event) => void change({ [key]: event.target.checked })} /> {label}
        </label>
      ))}
      <label>
        Wait at least
        <select value={settings.mail_digest_minutes} disabled={isBusy} onChange={(event) => void change({ mail_digest_minutes: Number(event.target.value) })}>
          {DIGEST_MINUTES.map((minutes) => (
            <option key={minutes} value={minutes}>
              {minutes} minutes
            </option>
          ))}
        </select>
      </label>
      <FormError message={error} />
    </div>
  );
}
