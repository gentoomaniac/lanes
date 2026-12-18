import { useEffect, useRef, useState } from "react";
import { useSearchParams } from "react-router";
import { api } from "../api";
import { FormError } from "../components/FormError";
import { useAction } from "../useAction";
import { CONFIRM_PARAM, completeConfirmation, confirmationNotice, confirmPurpose, type ConfirmPurpose, FOR_PARAM, turnOnPatch } from "./mailCopiesLogic";
import type { NotificationSettings } from "./types";

interface Props {
  /** Called with the settings the server answered with. */
  onSaved: (settings: NotificationSettings) => void;
}

const PATH = "/me/notification-settings";

/**
 * Where the link of a confirmation mail leads (/settings/preferences?confirm-mail=...&for=...): it
 * confirms the address and turns on what the mail was for. It is here and not in the block of a
 * feature because those blocks are hidden while their feature is unavailable, and the answer to
 * the link (an expired one included) must show whichever block is.
 */
export function MailConfirmation({ onSaved }: Props) {
  const [params, setParams] = useSearchParams();
  const { run, error } = useAction();
  const [notice, setNotice] = useState("");
  // What the notice is about; the link's own parameter is gone by then.
  const [shownPurpose, setShownPurpose] = useState<ConfirmPurpose>("copies");
  const token = params.get(CONFIRM_PARAM);
  const purpose = confirmPurpose(params.get(FOR_PARAM));
  const usedToken = useRef("");

  // The token works once, so a second run of the effect (React's development checks) must not use it again.
  useEffect(() => {
    if (!token || usedToken.current === token) return;
    usedToken.current = token;
    setShownPurpose(purpose);
    void run(async () => {
      const outcome = await completeConfirmation(token, {
        confirm: (confirmed) => api.post<void>("/me/notification-mail/confirm", { token: confirmed }),
        turnOn: () => api.patch<NotificationSettings>(PATH, turnOnPatch(purpose)),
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
      onSaved(await api.get<NotificationSettings>(PATH));
      setNotice(confirmationNotice(purpose, false));
    });
    // oxlint-disable-next-line react-hooks/exhaustive-deps -- run and onSaved are new on every render; the token decides when this runs
  }, [token]);

  if (!notice && !error) return null;
  return (
    <div className="stack">
      <h3>{shownPurpose === "summary" ? "Summary email" : "Mail copies"}</h3>
      {notice && (
        <p className="hint" role="status">
          {notice}
        </p>
      )}
      <FormError message={error} />
    </div>
  );
}
