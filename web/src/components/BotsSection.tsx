import { useCallback, useEffect, useState, type ChangeEvent, type FormEvent } from "react";
import { api, errorMessage } from "../api";
import { ApiTokensSection } from "./ApiTokensSection";
import { BotIcon } from "./Avatar";
import { AVATAR_TYPES, avatarFileProblem } from "./avatarFile";
import { useConfirm } from "./Confirm";
import { FormError } from "./FormError";
import { InlineEdit } from "./InlineEdit";

interface Bot {
  id: string;
  name: string;
  avatar_color: string;
  avatar_url: string | null;
  disabled: boolean;
  disabled_by_admin: boolean;
}

/**
 * Bot accounts: users that only exist for API tokens, for agents and scripts. In the profile
 * dialog they are the user's own; with a teamId they belong to the team (its owners and admins).
 */
export function BotsSection({ teamId }: { teamId?: string }) {
  const confirm = useConfirm();
  const [bots, setBots] = useState<Bot[]>([]);
  const [name, setName] = useState("");
  const [openTokensId, setOpenTokensId] = useState<string | null>(null);
  const [error, setError] = useState("");

  const load = useCallback(() => {
    const query = teamId ? `?team_id=${teamId}` : "";
    api.get<Bot[]>(`/bots${query}`).then(setBots, (e) => setError(errorMessage(e)));
  }, [teamId]);
  useEffect(load, [load]);

  const run = async (action: () => Promise<unknown>) => {
    setError("");
    try {
      await action();
      load();
      return true;
    } catch (e) {
      setError(errorMessage(e));
      return false;
    }
  };

  const create = async (event: FormEvent) => {
    event.preventDefault();
    if (await run(() => api.post("/bots", { name: name.trim(), team_id: teamId }))) setName("");
  };

  const chooseIcon = async (bot: Bot, event: ChangeEvent<HTMLInputElement>) => {
    const file = event.target.files?.[0];
    event.target.value = "";
    if (!file) return;
    const problem = avatarFileProblem(file);
    if (problem) return setError(problem);
    void run(() => api.upload(`/bots/${bot.id}/avatar`, file, () => {}, "PUT"));
  };

  const toggleDisabled = async (bot: Bot) => {
    if (!bot.disabled) {
      const confirmed = await confirm({
        title: "Disable bot?",
        message: `${bot.name} stops working at once and all its tokens are revoked.`,
        confirmLabel: "Disable bot",
        danger: true,
      });
      if (!confirmed) return;
    }
    void run(() => api.patch(`/bots/${bot.id}`, { disabled: !bot.disabled }));
  };

  const remove = async (bot: Bot) => {
    const confirmed = await confirm({
      title: "Delete bot?",
      message: `${bot.name} stops working and is removed from every board and team, and its tokens are revoked. What it wrote stays.`,
      confirmLabel: "Delete bot",
      danger: true,
    });
    if (confirmed) void run(() => api.delete(`/bots/${bot.id}`));
  };

  return (
    <fieldset className="bots">
      <legend>Bots</legend>
      <div className="stack">
        <p className="hint">
          A bot is an account for a script or an agent. It cannot log in; it works with its API tokens and can see only the boards and teams it was added to,
          like a person.
          {teamId ? " Owners and admins of the team manage the bots of the team." : ""}
        </p>
        <form className="api-token-form" onSubmit={create}>
          <input aria-label="Bot name" placeholder="Name, e.g. triage bot" maxLength={100} value={name} onChange={(e) => setName(e.target.value)} required />
          <button className="button">Create bot</button>
        </form>
        {bots.length > 0 && (
          <ul className="member-list">
            {bots.map((bot) => (
              <li key={bot.id} className="user-row">
                <div className="row">
                  <BotIcon color={bot.avatar_color} url={bot.avatar_url} />
                  <span className="member-name">
                    <InlineEdit value={bot.name} label="bot name" onSave={(value) => void run(() => api.patch(`/bots/${bot.id}`, { name: value }))} />
                  </span>
                  <span className="role-badge">bot</span>
                  {bot.disabled && <span className="role-badge status-revoked">{bot.disabled_by_admin ? "disabled by an admin" : "disabled"}</span>}
                </div>
                <div className="row user-actions">
                  <label className="button">
                    Change icon
                    <input type="file" accept={AVATAR_TYPES.join(",")} hidden aria-label={`Icon picture of ${bot.name}`} onChange={(e) => void chooseIcon(bot, e)} />
                  </label>
                  {bot.avatar_url && (
                    <button className="button" aria-label={`Remove icon of ${bot.name}`} onClick={() => void run(() => api.delete(`/bots/${bot.id}/avatar`))}>
                      Remove icon
                    </button>
                  )}
                  <button className="button" onClick={() => setOpenTokensId(openTokensId === bot.id ? null : bot.id)}>
                    Tokens
                  </button>
                  <button className="button" disabled={bot.disabled && bot.disabled_by_admin} onClick={() => void toggleDisabled(bot)}>
                    {bot.disabled ? "Enable" : "Disable"}
                  </button>
                  <button className="button" onClick={() => void remove(bot)}>
                    Delete
                  </button>
                </div>
                {openTokensId === bot.id && <ApiTokensSection basePath={`/bots/${bot.id}/tokens`} bot />}
              </li>
            ))}
          </ul>
        )}
        <FormError message={error} />
      </div>
    </fieldset>
  );
}
