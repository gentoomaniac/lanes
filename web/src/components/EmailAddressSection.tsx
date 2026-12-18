import { useEffect, useRef, useState } from "react";
import { useSearchParams } from "react-router";
import { api } from "../api";
import { CONFIRM_PARAM, FOR_PARAM } from "../notifications/mailCopiesLogic";
import type { NotificationSettings } from "../notifications/types";
import { useRegistrationInfo } from "../registration";
import { useAction } from "../useAction";
import { useLoad } from "../useLoad";
import { FormError } from "./FormError";

const SETTINGS_PATH = "/me/notification-settings";

/**
 * The address confirmation on the security page: the button that mails the link, and the landing of
 * that link (/settings/security?confirm-mail=...&for=two-factor). Two-step verification needs a
 * confirmed address while mail is set up (whatever the notification features are set to), so the page offers the mail only then. It shows nothing
 * while the address is confirmed or the server cannot send mail.
 */
export function EmailAddressSection() {
  const { data: settings, reload } = useLoad<NotificationSettings>(SETTINGS_PATH);
  // Whether mail is set up at all: not settings.mail_available, which also needs the admin switch of the notification copies.
  const isMailSetUp = useRegistrationInfo()?.mail_enabled ?? false;
  const [params, setParams] = useSearchParams();
  const { run, error, isBusy } = useAction();
  const [notice, setNotice] = useState("");
  const token = params.get(CONFIRM_PARAM);
  const usedToken = useRef("");

  // The token works once, so a second run of the effect (React's development checks) must not use it again.
  useEffect(() => {
    if (!token || usedToken.current === token) return;
    usedToken.current = token;
    void run(async () => {
      try {
        await api.post<void>("/me/email/confirm", { token });
        setNotice("Your address is confirmed.");
        await reload();
      } finally {
        setParams((current) => {
          const rest = new URLSearchParams(current);
          rest.delete(CONFIRM_PARAM);
          rest.delete(FOR_PARAM);
          return rest;
        }, { replace: true });
      }
    });
    // oxlint-disable-next-line react-hooks/exhaustive-deps -- run and reload are new on every render; the token decides when this runs
  }, [token]);

  const sendConfirmation = () =>
    run(async () => {
      await api.post<void>("/me/email/confirmation", { for: "two-factor" });
      setNotice("A link was mailed to your address. It works for 24 hours.");
    });

  const needsConfirmation = settings !== null && isMailSetUp && !settings.mail_confirmed;
  if (!needsConfirmation && !notice && !error) return null;
  return (
    <fieldset id="email-address">
      <legend>Email address</legend>
      <div className="stack">
        {needsConfirmation && (
          <>
            <p className="hint">Your address is not confirmed yet. Two-step verification can only be turned on for a confirmed address.</p>
            <div>
              <button className="button" onClick={() => void sendConfirmation()} disabled={isBusy}>
                Send confirmation mail
              </button>
            </div>
          </>
        )}
        {notice && (
          <p className="hint" role="status">
            {notice}
          </p>
        )}
        <FormError message={error} />
      </div>
    </fieldset>
  );
}
