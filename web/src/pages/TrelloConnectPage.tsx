import { useEffect, useState } from "react";
import { useNavigate } from "react-router";
import { api, errorMessage } from "../api";
import type { TrelloAccount } from "../types";
import "./import-trello.css";

/** Where Trello's authorize page sends the person back to, with the token in the URL fragment. */
export const CONNECT_PATH = "/import/trello/connect";

/**
 * The address of Trello's authorize page that returns the token to CONNECT_PATH. The state comes
 * from the server and comes back with the token: only a connection that this browser started is
 * accepted.
 */
export function trelloAuthorizeUrl(apiKey: string, state: string): string {
  const query = new URLSearchParams({
    expiration: "1hour",
    scope: "read",
    response_type: "token",
    name: "Lanes",
    key: apiKey,
    callback_method: "fragment",
    return_url: `${window.location.origin}${CONNECT_PATH}?state=${state}`,
  });
  return `https://trello.com/1/authorize?${query}`;
}

/**
 * Trello's authorize page for a pasted key, without a return address: Trello then shows the token
 * on its page for the user to copy into Lanes (read access, valid one hour).
 */
export function trelloManualTokenUrl(apiKey: string): string {
  const query = new URLSearchParams({ expiration: "1hour", scope: "read", response_type: "token", name: "Lanes", key: apiKey });
  return `https://trello.com/1/authorize?${query}`;
}

/**
 * The page Trello returns to. It hands the token from the fragment to the server and removes it
 * from the address bar and the history, so that it stays in the browser's memory for a moment only.
 */
export function TrelloConnectPage() {
  const navigate = useNavigate();
  const [error, setError] = useState("");
  // Read once: the fragment is cleared below, and effects may run twice in development.
  const [token] = useState(() => new URLSearchParams(window.location.hash.slice(1)).get("token"));
  const [state] = useState(() => new URLSearchParams(window.location.search).get("state"));

  useEffect(() => {
    window.history.replaceState(null, "", CONNECT_PATH);
    if (!token) {
      setError("Trello did not send a token. Go back and connect again.");
      return;
    }
    api.put<TrelloAccount>("/import/trello/connection", { token, state }).then(
      () => navigate("/import/trello", { replace: true }),
      (e) => setError(errorMessage(e)),
    );
  }, [navigate, token, state]);

  return (
    <main className="page import-page">
      <h1>Connecting to Trello</h1>
      {error ? (
        <>
          <p className="form-error" role="alert">{error}</p>
          <a href="/import/trello">Back to the import</a>
        </>
      ) : (
        <p className="page-message">Checking the token…</p>
      )}
    </main>
  );
}
