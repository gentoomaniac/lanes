import { useState, type FormEvent } from "react";
import { errorMessage } from "../api";
import { Dialog } from "./Dialog";
import { FormError } from "./FormError";

interface Props {
  title: string;
  /** Why a code is asked for. */
  description: string;
  submitLabel: string;
  /** Does what the code is for. A refusal it throws is shown in the dialog, which stays open. */
  onSubmit: (code: string) => Promise<void>;
  onCancel: () => void;
}

/** Asks for a current code of the authenticator app, or a recovery code, for a sensitive action. */
export function CodeDialog({ title, description, submitLabel, onSubmit, onCancel }: Props) {
  const [code, setCode] = useState("");
  const [error, setError] = useState("");
  const [isSending, setIsSending] = useState(false);

  const submit = async (event: FormEvent) => {
    event.preventDefault();
    if (isSending || code.trim() === "") return;
    setIsSending(true);
    setError("");
    try {
      await onSubmit(code);
    } catch (e) {
      setError(errorMessage(e));
      setIsSending(false);
    }
  };

  return (
    <Dialog title={title} onClose={onCancel} role="alertdialog" className="confirm-dialog">
      <form className="dialog-body stack" onSubmit={submit}>
        <h2>{title}</h2>
        <p>{description}</p>
        <label>
          Code from your authenticator app, or a recovery code
          <input value={code} onChange={(e) => setCode(e.target.value)} autoFocus autoComplete="one-time-code" autoCapitalize="characters" spellCheck={false} maxLength={40} />
        </label>
        <FormError message={error} />
        <div className="dialog-footer">
          <button type="button" className="button" onClick={onCancel}>
            Cancel
          </button>
          <button className="button primary" disabled={isSending || code.trim() === ""}>
            {submitLabel}
          </button>
        </div>
      </form>
    </Dialog>
  );
}
