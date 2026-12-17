import { useState, type FormEvent } from "react";
import { api } from "../api";
import { useRegistrationInfo } from "../registration";
import { useSession } from "../session";
import type { Invite, Team } from "../types";
import { useAction } from "../useAction";
import { useLoad } from "../useLoad";
import { CopyField } from "./CopyField";
import { FormError } from "./FormError";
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
  const { data: invites, error: loadError, reload } = useLoad<Invite[]>(teamId ? `/invites?team_id=${teamId}` : "/invites", []);
  const { run, error: actionError } = useAction(reload);
  const error = actionError || loadError;
  const [chosenTeamId, setChosenTeamId] = useState("");
  const [hours, setHours] = useState(7 * 24);
  const [maxUses, setMaxUses] = useState(1);
  const [newLink, setNewLink] = useState("");
  const [emails, setEmails] = useState("");
  const [mailResult, setMailResult] = useState("");
  const canMail = useRegistrationInfo()?.mail_enabled ?? false;
  // An admin whose right a group gave invites into the teams they run through a membership only.
  const isViaSSO = !!useSession().user?.is_admin_via_sso;
  const invitableTeams = isViaSSO ? teams.filter((team) => team.my_role === "owner" || team.my_role === "admin") : teams;

  const create = (event: FormEvent) => {
    event.preventDefault();
    return run(async () => {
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
    });
  };

  const revoke = (invite: Invite) => run(() => api.delete(`/invites/${invite.id}`));

  return (
    <div className="invite-links stack">
      <form className="invite-form" onSubmit={create}>
        {!teamId && (
          <label>
            For
            <select value={chosenTeamId} onChange={(e) => setChosenTeamId(e.target.value)}>
              <option value="">Whole server</option>
              {invitableTeams.map((team) => (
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
      <FormError message={error} />

      {newLink && (
        <div className="invite-new">
          {mailResult && <p className="hint">{mailResult}</p>}
          <p className="hint">Copy the link now, it is not shown again.</p>
          <CopyField value={newLink} ariaLabel="Invite link" buttonLabel="Copy link" />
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
