import { useCallback, useEffect, useRef, useState, type FormEvent } from "react";
import { api, errorMessage } from "../api";
import { useRegistrationInfo } from "../registration";
import type { Invite, Team } from "../types";
import { onSubmitShortcut } from "./submitShortcut";

const EXPIRY_CHOICES = [
  { hours: 24, label: "1 day" },
  { hours: 7 * 24, label: "7 days" },
  { hours: 30 * 24, label: "30 days" },
];

/** What the server did with the addresses of a new invite. */
type CreatedInvite = Invite & { mailed?: string[]; mail_failed?: string[] };

interface InviteLinksProps {
  /** Fixed team (team page). Without it, the admin picks one of `teams` or the whole server. */
  teamId?: string;
  teams?: Team[];
}

/** Creates, lists and revokes invite links. A new link is only visible right after creating it. */
export function InviteLinks({ teamId, teams = [] }: InviteLinksProps) {
  const [invites, setInvites] = useState<Invite[]>([]);
  const [chosenTeamId, setChosenTeamId] = useState("");
  const [hours, setHours] = useState(7 * 24);
  const [maxUses, setMaxUses] = useState(1);
  const [newLink, setNewLink] = useState("");
  const [emails, setEmails] = useState("");
  const [mailResult, setMailResult] = useState("");
  const canMail = useRegistrationInfo()?.mail_enabled ?? false;
  const [error, setError] = useState("");
  const linkInput = useRef<HTMLInputElement>(null);

  const load = useCallback(() => {
    api.get<Invite[]>(teamId ? `/invites?team_id=${teamId}` : "/invites").then(setInvites, (e) => setError(errorMessage(e)));
  }, [teamId]);
  useEffect(load, [load]);

  const create = async (event: FormEvent) => {
    event.preventDefault();
    setError("");
    try {
      const team = teamId ?? (chosenTeamId || undefined);
      const addresses = emails.split(/[\s,;]+/).filter(Boolean);
      const created = await api.post<CreatedInvite>("/invites", { team_id: team, expires_in_hours: hours, max_uses: maxUses, emails: addresses });
      setNewLink(`${window.location.origin}/register?invite=${created.token}`);
      setEmails("");
      setMailResult(
        [
          created.mailed?.length ? `Sent to ${created.mailed.join(", ")}.` : "",
          created.mail_failed?.length ? `Could not send to ${created.mail_failed.join(", ")}. Copy the link and send it yourself.` : "",
        ]
          .filter(Boolean)
          .join(" "),
      );
      load();
    } catch (e) {
      setError(errorMessage(e));
    }
  };

  const revoke = async (invite: Invite) => {
    try {
      await api.delete(`/invites/${invite.id}`);
      load();
    } catch (e) {
      setError(errorMessage(e));
    }
  };

  // execCommand because navigator.clipboard only exists on HTTPS, and Lanes often runs on a LAN over HTTP.
  const copy = () => {
    linkInput.current?.select();
    document.execCommand("copy");
  };

  return (
    <div className="invite-links stack">
      <form className="invite-form" onSubmit={create}>
        {!teamId && (
          <label>
            For
            <select value={chosenTeamId} onChange={(e) => setChosenTeamId(e.target.value)}>
              <option value="">Whole server</option>
              {teams.map((team) => (
                <option key={team.id} value={team.id}>
                  Team {team.name}
                </option>
              ))}
            </select>
          </label>
        )}
        <label>
          Expires after
          <select value={hours} onChange={(e) => setHours(Number(e.target.value))}>
            {EXPIRY_CHOICES.map((choice) => (
              <option key={choice.hours} value={choice.hours}>
                {choice.label}
              </option>
            ))}
          </select>
        </label>
        <label>
          Uses
          <input type="number" min={1} max={1000} value={maxUses} onChange={(e) => setMaxUses(Number(e.target.value))} required />
        </label>
        {canMail && (
          <label>
            Send the link to (optional, up to 20 addresses)
            <textarea
              rows={2}
              value={emails}
              onChange={(e) => setEmails(e.target.value)}
              onKeyDown={onSubmitShortcut((event) => event.currentTarget.form?.requestSubmit())}
              placeholder="ann@example.com, bob@example.com"
            />
          </label>
        )}
        <button className="button primary">{emails.trim() ? "Create link and send" : "Create link"}</button>
      </form>
      {error && <p className="form-error">{error}</p>}

      {newLink && (
        <div className="invite-new">
          {mailResult && <p className="hint">{mailResult}</p>}
          <p className="hint">Copy the link now, it is not shown again.</p>
          <div className="row">
            <input ref={linkInput} readOnly aria-label="Invite link" value={newLink} onFocus={(e) => e.target.select()} />
            <button className="button" onClick={copy}>
              Copy link
            </button>
          </div>
        </div>
      )}

      {invites.length > 0 && (
        <ul className="member-list">
          {invites.map((invite) => (
            <li key={invite.id} className="member-row">
              <span className="member-name">
                {invite.team_name ? `Team ${invite.team_name}` : "Whole server"}
                <span className="hint">
                  {" "}
                  {invite.uses}/{invite.max_uses} used, expires {new Date(invite.expires_at).toLocaleDateString()}
                  {invite.created_by_name && `, by ${invite.created_by_name}`}
                </span>
              </span>
              <span className={`role-badge status-${invite.status}`}>{invite.status}</span>
              {invite.status === "active" && (
                <button className="button" onClick={() => void revoke(invite)}>
                  Revoke
                </button>
              )}
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}
