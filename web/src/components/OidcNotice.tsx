import { useSearchParams } from "react-router";

const MESSAGES: Record<string, { text: string; isError: boolean }> = {
  linked: { text: "The account is linked. You can now sign in with it.", isError: false },
  failed: { text: "Signing in with the provider did not work. Try again.", isError: true },
  unavailable: { text: "Single sign-on is not available right now.", isError: true },
  limited: { text: "Too many sign-in attempts from this address, try again later.", isError: true },
  already_linked: { text: "That provider account is linked to another user already, or you have one linked.", isError: true },
};

/** What the provider's redirect back to a logged-in page tells: an account linked, or why it was not. */
export function OidcNotice() {
  const [params, setParams] = useSearchParams();
  const code = params.get("oidc_notice") ?? params.get("oidc_error") ?? "";
  const message = MESSAGES[code];
  if (!message) return null;
  const dismiss = () => {
    params.delete("oidc_notice");
    params.delete("oidc_error");
    setParams(params, { replace: true });
  };
  return (
    <p className={message.isError ? "form-error" : "form-ok"} role="status">
      {message.text}{" "}
      <button className="button" onClick={dismiss}>
        OK
      </button>
    </p>
  );
}
