import { useEffect, useState } from "react";
import { Link } from "react-router";
import { api, errorMessage } from "../../api";
import { ApiTokensSection } from "../../components/ApiTokensSection";
import { BotsSection } from "../../components/BotsSection";
import { FormError } from "../../components/FormError";
import type { TrelloAccount } from "../../types";
import { OnlineOnly } from "./OnlineOnly";

/** What the logged-in Trello account is connected to Lanes for, if it is: a short-lived import connection. */
function TrelloConnectionSection() {
  const [account, setAccount] = useState<TrelloAccount | null>(null);
  const [error, setError] = useState("");
  useEffect(() => {
    api.get<TrelloAccount>("/import/trello/account").then(setAccount, (e) => setError(errorMessage(e)));
  }, []);

  const disconnect = async () => {
    setError("");
    try {
      await api.delete("/import/trello/connection");
      setAccount(await api.get<TrelloAccount>("/import/trello/account"));
    } catch (e) {
      setError(errorMessage(e));
    }
  };

  return (
    <fieldset>
      <legend>Trello</legend>
      {account?.connected ? (
        <p className="row">
          <span>
            Connected as <strong>@{account.trello_username}</strong>
            {account.expires_at && <span className="hint"> until {new Date(account.expires_at).toLocaleTimeString()}</span>}
          </span>
          <button className="button" onClick={() => void disconnect()}>
            Disconnect
          </button>
        </p>
      ) : (
        <p className="hint">Not connected. A connection is made on the import page and only lasts for an import.</p>
      )}
      <Link to="/import/trello">Import from Trello</Link>
      <FormError message={error} />
    </fieldset>
  );
}

/** API tokens, bots and the connected Trello account: what acts on behalf of this user. */
export function ApplicationsPage() {
  return (
    <div className="stack">
      <h1>Applications</h1>
      <OnlineOnly what="This page">
        <ApiTokensSection />
        <BotsSection />
        <TrelloConnectionSection />
      </OnlineOnly>
    </div>
  );
}
