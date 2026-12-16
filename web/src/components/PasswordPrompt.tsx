import { useEffect, useRef, useState, type FormEvent } from "react";
import { api, errorMessage, setPasswordPrompt } from "../api";
import type { Identities } from "../types";
import { Dialog } from "./Dialog";
import { FormError } from "./FormError";
import { useCancelOnEscape } from "./useCancelOnEscape";

/**
 * Shows the "Confirm your password" dialog when a request needs a recently confirmed password
 * (see setPasswordPrompt in api.ts): it asks the server to open the window, then the request is retried.
 */
export function PasswordPromptProvider() {
  const [isOpen, setIsOpen] = useState(false);
  // The answer every request waiting for the password shares.
  const answer = useRef<{ promise: Promise<void>; settle: (isConfirmed: boolean) => void } | null>(null);

  useEffect(() => {
    setPasswordPrompt(() => {
      if (!answer.current) {
        let settle = (_isConfirmed: boolean) => {};
        const promise = new Promise<void>((resolve, reject) => {
          settle = (isConfirmed) => (isConfirmed ? resolve() : reject());
        });
        answer.current = { promise, settle };
        setIsOpen(true);
      }
      return answer.current.promise;
    });
    return () => setPasswordPrompt(null);
  }, []);

  const close = (isConfirmed: boolean) => {
    answer.current?.settle(isConfirmed);
    answer.current = null;
    setIsOpen(false);
  };

  return isOpen ? <PasswordDialog onConfirmed={() => close(true)} onCancel={() => close(false)} /> : null;
}

function PasswordDialog({ onConfirmed, onCancel }: { onConfirmed: () => void; onCancel: () => void }) {
  const [password, setPassword] = useState("");
  const [error, setError] = useState("");
  const [isSending, setIsSending] = useState(false);
  // Accounts linked to a provider can confirm by signing in there again; those without a password must.
  const [identities, setIdentities] = useState<Identities | null>(null);
  useEffect(() => {
    api.get<Identities>("/me/identities").then(setIdentities, () => {});
  }, []);
  const provider = identities?.identities.find((identity) => identity.is_current && identity.can_confirm_identity);
  const confirmWithProvider = async () => {
    try {
      const { url } = await api.post<{ url: string }>("/me/sudo/oidc", {
        next: window.location.pathname + window.location.search,
        provider: provider?.provider,
      });
      window.location.assign(url);
    } catch (e) {
      setError(errorMessage(e));
    }
  };
  useCancelOnEscape(onCancel);

  const submit = async (event: FormEvent) => {
    event.preventDefault();
    if (isSending || password === "") return;
    setIsSending(true);
    try {
      await api.post("/me/sudo", { password });
      onConfirmed();
    } catch (e) {
      setError(errorMessage(e));
      setIsSending(false);
    }
  };

  return (
    <Dialog title="Confirm your password" onClose={onCancel} role="alertdialog" className="confirm-dialog">
      <form className="dialog-body stack" onSubmit={submit}>
        <h2>Confirm your password</h2>
        <p>This is a sensitive action. Enter your password to continue.</p>
        <label>
          Your password
          <input type="password" value={password} onChange={(e) => setPassword(e.target.value)} autoFocus autoComplete="current-password" />
        </label>
        <FormError message={error} />
        {provider && (
          <button type="button" className="button" onClick={() => void confirmWithProvider()}>
            Confirm with {provider.name}
          </button>
        )}
        <div className="dialog-footer">
          <button type="button" className="button" onClick={onCancel}>
            Cancel
          </button>
          <button className="button primary" disabled={isSending || password === ""}>
            Confirm
          </button>
        </div>
      </form>
    </Dialog>
  );
}
