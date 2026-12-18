import { useEffect, useRef, useState } from "react";
import { setCodePrompt } from "../api";
import { CodeDialog } from "./CodeDialog";

/**
 * Shows the dialog that asks for a current code when a request needs one (see setCodePrompt in
 * api.ts): linking a login provider, making an admin or changing the sign-in settings while the
 * account has two-step verification on. The request is retried with the code.
 */
export function CodePromptProvider() {
  const [isOpen, setIsOpen] = useState(false);
  // The answer every request waiting for a code shares, as with the password.
  const answer = useRef<{ promise: Promise<string>; settle: (code: string | null) => void } | null>(null);

  useEffect(() => {
    setCodePrompt(() => {
      if (!answer.current) {
        let settle = (_code: string | null) => {};
        const promise = new Promise<string>((resolve, reject) => {
          settle = (code) => (code === null ? reject() : resolve(code));
        });
        answer.current = { promise, settle };
        setIsOpen(true);
      }
      return answer.current.promise;
    });
    return () => setCodePrompt(null);
  }, []);

  const close = (code: string | null) => {
    answer.current?.settle(code);
    answer.current = null;
    setIsOpen(false);
  };

  if (!isOpen) return null;
  return (
    <CodeDialog
      title="Enter a code"
      description="This change could give someone another way into your account, so it needs a current code from your authenticator app (or a recovery code)."
      submitLabel="Continue"
      onSubmit={async (code) => close(code)}
      onCancel={() => close(null)}
    />
  );
}
