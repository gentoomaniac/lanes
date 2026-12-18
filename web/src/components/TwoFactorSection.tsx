import { useState } from "react";
import { api } from "../api";
import { useSession } from "../session";
import { RECOVERY_WARNING_AT, recoveryNotice, type TwoFactorSetup, type TwoFactorStatus } from "../twoFactor";
import { useAction } from "../useAction";
import { useLoad } from "../useLoad";
import { CodeDialog } from "./CodeDialog";
import { FormError } from "./FormError";
import { RecoveryCodesDialog, TwoFactorSetupDialog } from "./TwoFactorSetupDialog";

type OpenDialog = { kind: "setup"; setup: TwoFactorSetup } | { kind: "turn-off" } | { kind: "new-codes" } | { kind: "codes"; codes: string[] };

/**
 * The two-step verification block of the security page: its state, turning it on (the setup dialog
 * with the QR code), turning it off and making new recovery codes. The password is asked for by
 * the shared dialog, a code by this block's own.
 */
export function TwoFactorSection() {
  const { user } = useSession();
  const { data: status, reload } = useLoad<TwoFactorStatus>("/me/two-factor");
  const { run, error, isBusy } = useAction(reload);
  const [dialog, setDialog] = useState<OpenDialog | null>(null);
  if (!status || !user) return null;

  const startSetup = () => run(async () => setDialog({ kind: "setup", setup: await api.post<TwoFactorSetup>("/me/two-factor/setup") }));
  const finish = async () => {
    setDialog(null);
    await reload();
  };

  return (
    <fieldset id="two-factor">
      <legend>Two-step verification</legend>
      <div className="stack">
        <p className="hint">Keep your account extra secure with a second login step.</p>
        {status.enabled ? (
          <>
            <p>
              Two-step verification is <strong>on</strong>. Logging in with your password asks for a code from your authenticator app. {status.recovery_codes_left} recovery{" "}
              {status.recovery_codes_left === 1 ? "code is" : "codes are"} left.
            </p>
            {status.recovery_codes_left <= RECOVERY_WARNING_AT && <p className="form-error">{recoveryNotice(status.recovery_codes_left)}</p>}
            <div className="row">
              <button className="button" onClick={() => setDialog({ kind: "new-codes" })}>
                Make new recovery codes
              </button>
              <button className="button" onClick={() => setDialog({ kind: "turn-off" })}>
                Turn off
              </button>
            </div>
          </>
        ) : (
          <>
            <p>
              Two-step verification is <strong>off</strong>.
            </p>
            <div>
              <button className="button primary" onClick={() => void startSetup()} disabled={isBusy}>
                Turn on
              </button>
            </div>
          </>
        )}
        {!status.has_password && <p className="hint">It only applies to logging in with a password. Signing in with Google, GitHub or single sign-on never asks for a code.</p>}
        {status.has_password && <p className="hint">Signing in with Google, GitHub or single sign-on does not ask for a code: that provider protects the login.</p>}
        <FormError message={error} />
      </div>
      {dialog?.kind === "setup" && <TwoFactorSetupDialog setup={dialog.setup} email={user.email} onDone={() => void finish()} onCancel={() => setDialog(null)} />}
      {dialog?.kind === "turn-off" && (
        <CodeDialog
          title="Turn off two-step verification"
          description="Logging in with your password will no longer ask for a code, and your recovery codes stop working."
          submitLabel="Turn off"
          onSubmit={async (code) => {
            await api.post("/me/two-factor/disable", { code });
            await finish();
          }}
          onCancel={() => setDialog(null)}
        />
      )}
      {dialog?.kind === "new-codes" && (
        <CodeDialog
          title="Make new recovery codes"
          description="The codes you have now stop working. If you think someone saw them, or you signed out everywhere, make new ones."
          submitLabel="Make new codes"
          onSubmit={async (code) => {
            const made = await api.post<{ recovery_codes: string[] }>("/me/two-factor/recovery-codes", { code });
            setDialog({ kind: "codes", codes: made.recovery_codes });
          }}
          onCancel={() => setDialog(null)}
        />
      )}
      {dialog?.kind === "codes" && <RecoveryCodesDialog email={user.email} codes={dialog.codes} onClose={() => void finish()} />}
    </fieldset>
  );
}
