import { useCallback, useEffect, useRef, useState, type FormEvent } from "react";
import { api, errorMessage } from "../api";
import { formatDateTime } from "../board/dates";
import { useConfirm } from "./Confirm";

interface ApiToken {
  id: string;
  name: string;
  prefix: string;
  created_at: string;
  expires_at: string | null;
  last_used_at: string | null;
  scope: "read" | "write";
}

const EXPIRY_CHOICES: { days: number | null; label: string }[] = [
  { days: 30, label: "30 days" },
  { days: 90, label: "90 days" },
  { days: 365, label: "1 year" },
  { days: null, label: "Never" },
];

/**
 * The "API tokens" part of the profile dialog: tokens let scripts and agents act as this user.
 * With a basePath it manages the tokens of a bot instead (`/bots/<id>/tokens`).
 */
export function ApiTokensSection({ basePath = "/me/tokens", bot = false }: { basePath?: string; bot?: boolean }) {
  const confirm = useConfirm();
  const [tokens, setTokens] = useState<ApiToken[]>([]);
  const [name, setName] = useState("");
  const [days, setDays] = useState<number | null>(90);
  const [scope, setScope] = useState<ApiToken["scope"]>("write");
  const [newSecret, setNewSecret] = useState("");
  const [error, setError] = useState("");
  const secretInput = useRef<HTMLInputElement>(null);

  const load = useCallback(() => {
    api.get<ApiToken[]>(basePath).then(setTokens, (e) => setError(errorMessage(e)));
  }, [basePath]);
  useEffect(load, [load]);

  const create = async (event: FormEvent) => {
    event.preventDefault();
    setError("");
    try {
      const created = await api.post<ApiToken & { token: string }>(basePath, { name: name.trim(), expires_in_days: days, scope });
      setNewSecret(created.token);
      setName("");
      load();
    } catch (e) {
      setError(errorMessage(e));
    }
  };

  const revoke = async (token: ApiToken) => {
    const confirmed = await confirm({
      title: "Revoke token?",
      message: `Anything using "${token.name}" stops working at once.`,
      confirmLabel: "Revoke token",
      danger: true,
    });
    if (!confirmed) return;
    setError("");
    try {
      await api.delete(`${basePath}/${token.id}`);
      load();
    } catch (e) {
      setError(errorMessage(e));
    }
  };

  // execCommand because navigator.clipboard only exists on HTTPS, and Lanes often runs on a LAN over HTTP.
  const copy = () => {
    secretInput.current?.select();
    document.execCommand("copy");
  };

  return (
    <fieldset id={bot ? undefined : "api-tokens"} className="api-tokens">
      <legend>API tokens</legend>
      <div className="stack">
        <p className="hint">
          {bot
            ? "A token lets a script or an agent use Lanes as this bot, with the access the bot has. Keep it secret."
            : "A token lets a script or an agent use Lanes as you, with your access. Keep it secret."}
        </p>
        <form className="api-token-form" onSubmit={create}>
          <input aria-label="Token name" placeholder="Name, e.g. build agent" maxLength={100} value={name} onChange={(e) => setName(e.target.value)} required />
          <select aria-label="Expires after" value={days ?? ""} onChange={(e) => setDays(e.target.value === "" ? null : Number(e.target.value))}>
            {EXPIRY_CHOICES.map((choice) => (
              <option key={choice.label} value={choice.days ?? ""}>
                {choice.days === null ? "Never expires" : `Expires in ${choice.label}`}
              </option>
            ))}
          </select>
          <select aria-label="Scope" value={scope} onChange={(e) => setScope(e.target.value as ApiToken["scope"])}>
            <option value="write">Read and write</option>
            <option value="read">Read only</option>
          </select>
          <button className="button">Create token</button>
        </form>

        {newSecret && (
          <div className="api-token-new stack">
            <p className="warning-note">Copy this token now. It is not shown again.</p>
            <div className="row">
              <input ref={secretInput} readOnly aria-label="New API token" value={newSecret} onFocus={(e) => e.target.select()} />
              <button className="button" onClick={copy}>
                Copy token
              </button>
            </div>
          </div>
        )}

        {tokens.length > 0 && (
          <ul className="member-list">
            {tokens.map((token) => (
              <li key={token.id} className="member-row">
                <span className="member-name">
                  {token.name}
                  <span className="hint">
                    {" "}
                    {token.prefix}…, {token.scope === "read" ? "read only, " : ""}created {formatDateTime(token.created_at)},{" "}
                    {token.last_used_at ? `last used ${formatDateTime(token.last_used_at)}` : "never used"},{" "}
                    {token.expires_at ? (new Date(token.expires_at) < new Date() ? "expired" : `expires ${formatDateTime(token.expires_at)}`) : "never expires"}
                  </span>
                </span>
                <button className="button" onClick={() => void revoke(token)}>
                  Revoke
                </button>
              </li>
            ))}
          </ul>
        )}
        {error && <p className="form-error">{error}</p>}
      </div>
    </fieldset>
  );
}
