import { Link } from "react-router";
import { api } from "../../api";
import { ApiTokensSection } from "../../components/ApiTokensSection";
import { BotsSection } from "../../components/BotsSection";
import { FormError } from "../../components/FormError";
import type { TrelloAccount } from "../../types";
import { useAction } from "../../useAction";
import { useLoad } from "../../useLoad";
import { OnlineOnly } from "./OnlineOnly";

/** What the logged-in Trello account is connected to Lanes for, if it is: a short-lived import connection. */
function TrelloConnectionSection() {
  const { data: account, error: loadError, reload } = useLoad<TrelloAccount>("/import/trello/account");
  const { run, error: actionError } = useAction(reload);
  const error = actionError || loadError;

  const disconnect = () => run(() => api.delete("/import/trello/connection"));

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
