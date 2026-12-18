import { useState, type FormEvent } from "react";
import { errorMessage } from "../api";
import { useSession } from "../session";
import { Dialog } from "./Dialog";
import { FormError } from "./FormError";

/**
 * The breach button of the security page: ends every session, token and invite link of the user. The
 * unlink choice is only offered when logins are linked and a password remains to log in with.
 */
export function SignOutEverywhereSection({ canUnlinkProviders }: { canUnlinkProviders: boolean }) {
  const [isOpen, setIsOpen] = useState(false);
  return (
    <fieldset id="sign-out-everywhere">
      <legend>Sign out everywhere</legend>
      <div className="stack">
        <p className="hint">
          “Sign out all other devices” above keeps this one. If you think someone else got into your account, this ends all your sessions, this one too, and your API tokens and invite links at once.
        </p>
        <div>
          <button className="button danger-solid" onClick={() => setIsOpen(true)}>
            Sign out everywhere
          </button>
        </div>
      </div>
      {isOpen && <SignOutEverywhereDialog canUnlinkProviders={canUnlinkProviders} onClose={() => setIsOpen(false)} />}
    </fieldset>
  );
}

function SignOutEverywhereDialog({ canUnlinkProviders, onClose }: { canUnlinkProviders: boolean; onClose: () => void }) {
  const { signOutEverywhere } = useSession();
  const [unlinkProviders, setUnlinkProviders] = useState(false);
  const [error, setError] = useState("");
  const [isSending, setIsSending] = useState(false);

  const submit = async (event: FormEvent) => {
    event.preventDefault();
    if (isSending) return;
    setIsSending(true);
    setError("");
    try {
      // Needs the password confirmed recently; api.ts asks for it and retries.
      await signOutEverywhere(unlinkProviders);
    } catch (e) {
      setError(errorMessage(e));
      setIsSending(false);
    }
  };

  return (
    <Dialog title="Sign out everywhere?" onClose={onClose} role="alertdialog" className="confirm-dialog">
      <form className="dialog-body stack" onSubmit={submit}>
        <h2>Sign out everywhere?</h2>
        <p>This signs you out on every device, this one too, and you land on the login page. It also:</p>
        <ul>
          <li>ends your API tokens and the tokens of your bots (the bots stay),</li>
          <li>revokes the invite links you made.</li>
        </ul>
        <p>Your password stays as it is. If someone knows it, change it afterwards.</p>
        {canUnlinkProviders && (
          <label className="picker-row">
            <input type="checkbox" checked={unlinkProviders} onChange={(e) => setUnlinkProviders(e.target.checked)} />
            Also unlink Google, GitHub and single sign-on
          </label>
        )}
        <FormError message={error} />
        <div className="dialog-footer">
          <button type="button" className="button" onClick={onClose} autoFocus>
            Cancel
          </button>
          <button className="button danger-solid" disabled={isSending}>
            Sign out everywhere
          </button>
        </div>
      </form>
    </Dialog>
  );
}
