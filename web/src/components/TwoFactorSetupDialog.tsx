import { useState, type FormEvent } from "react";
import { api, errorMessage } from "../api";
import { recoveryCodesFile, type TwoFactorSetup } from "../twoFactor";
import { CopyButton, CopyField } from "./CopyField";
import { Dialog } from "./Dialog";
import { FormError } from "./FormError";
import { QrCode } from "./QrCode";

/** The recovery codes, shown once: to copy or download, and the dialog closes only once they are saved. */
export function RecoveryCodesDialog({ email, codes, onClose }: { email: string; codes: string[]; onClose: () => void }) {
  const [hasSaved, setHasSaved] = useState(false);
  const download = () => {
    const url = URL.createObjectURL(new Blob([recoveryCodesFile(email, codes, new Date())], { type: "text/plain" }));
    const link = document.createElement("a");
    link.href = url;
    link.download = "lanes-recovery-codes.txt";
    link.click();
    URL.revokeObjectURL(url);
  };
  // Neither Escape nor a click outside closes it: the codes are not shown again.
  return (
    <Dialog title="Your recovery codes" onClose={() => {}} className="confirm-dialog">
      <div className="dialog-body stack">
        <h2>Your recovery codes</h2>
        <p>Each code works once, in place of the code of your authenticator app. Keep them somewhere safe: they are not shown again.</p>
        <ul className="recovery-codes">
          {codes.map((code) => (
            <li key={code}>{code}</li>
          ))}
        </ul>
        <div className="row">
          <CopyButton text={codes.join("\n")} label="Copy" />
          <button type="button" className="button" onClick={download}>
            Download .txt
          </button>
        </div>
        <label className="picker-row">
          <input type="checkbox" checked={hasSaved} onChange={(e) => setHasSaved(e.target.checked)} />I have saved these codes
        </label>
        <div className="dialog-footer">
          <button className="button primary" disabled={!hasSaved} onClick={onClose}>
            Close
          </button>
        </div>
      </div>
    </Dialog>
  );
}

/**
 * Turning two-step verification on, after its secret was made: the QR code, the key for an app
 * that cannot scan, and the first code, which turns it on; then the recovery codes. The secret
 * and the codes live in this component's state only.
 */
export function TwoFactorSetupDialog({ setup, email, onDone, onCancel }: { setup: TwoFactorSetup; email: string; onDone: () => void; onCancel: () => void }) {
  const [code, setCode] = useState("");
  const [recoveryCodes, setRecoveryCodes] = useState<string[] | null>(null);
  const [error, setError] = useState("");
  const [isSending, setIsSending] = useState(false);

  if (recoveryCodes) return <RecoveryCodesDialog email={email} codes={recoveryCodes} onClose={onDone} />;

  const submit = async (event: FormEvent) => {
    event.preventDefault();
    if (isSending || code.trim() === "") return;
    setIsSending(true);
    setError("");
    try {
      setRecoveryCodes((await api.post<{ recovery_codes: string[] }>("/me/two-factor/enable", { code })).recovery_codes);
    } catch (e) {
      setError(errorMessage(e));
      setIsSending(false);
    }
  };

  return (
    <Dialog title="Turn on two-step verification" onClose={onCancel} className="confirm-dialog">
      <form className="dialog-body stack" onSubmit={submit}>
        <h2>Turn on two-step verification</h2>
        <p>Scan this code with an authenticator app, then enter the 6-digit code the app shows.</p>
        <QrCode text={setup.otpauth_uri} label="QR code with the key of your authenticator app" />
        <details>
          <summary>Can't scan? Enter this key</summary>
          <CopyField value={setup.secret} ariaLabel="Setup key" buttonLabel="Copy key" />
        </details>
        <label>
          Code from the app
          <input value={code} onChange={(e) => setCode(e.target.value)} autoFocus autoComplete="one-time-code" inputMode="numeric" pattern="[0-9 ]*" maxLength={7} />
        </label>
        <FormError message={error} />
        <div className="dialog-footer">
          <button type="button" className="button" onClick={onCancel}>
            Cancel
          </button>
          <button className="button primary" disabled={isSending || code.trim() === ""}>
            Turn on
          </button>
        </div>
      </form>
    </Dialog>
  );
}
