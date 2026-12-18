import { useEffect } from "react";
import { Link, useSearchParams } from "react-router";
import { useActivityFeed } from "../../board/card/useActivityFeed";
import { describeChange } from "../../board/card/describeChange";
import { formatDateTime } from "../../board/dates";
import { BotIcon } from "../../components/Avatar";
import type { MyActivityItem, MyBot } from "../../types";
import { useLoad } from "../../useLoad";
import { OnlineOnly } from "./OnlineOnly";
import "../../board/archive.css";

/**
 * The changes read from `path`; `actorName` says who made one (the personal view says "You").
 * `onNotFound` is told when the server does not know what the path asks for.
 */
function ActivityList({ path, actorName, emptyHint, onNotFound }: { path: string; actorName: (item: MyActivityItem) => string; emptyHint: string; onNotFound?: () => void }) {
  const { items, hasOlder, isLoading, isLoadingOlder, error, loadOlder } = useActivityFeed<MyActivityItem>(path);
  useEffect(() => {
    if (error?.status === 404) onNotFound?.();
  }, [error, onNotFound]);

  if (error) return <p className="form-error">{error.message}</p>;
  if (isLoading) return <p className="hint">Loading…</p>;
  if (items.length === 0) return <p className="hint">{emptyHint}</p>;
  return (
    <>
      <ul className="archive-items">
        {items.map((item) => (
          <li key={item.id} className="archive-item">
            <div className="archive-item-main">
              {actorName(item)} {describeChange(item, null, "a card")}
              {item.card_id && item.card_title && (
                <Link className="archive-item-title" to={`/b/${item.board_id}/c/${item.card_id}`}>
                  {item.card_title}
                </Link>
              )}
              <p className="archive-item-meta">
                <Link to={`/b/${item.board_id}`}>{item.board_title}</Link> · {formatDateTime(item.created_at)}
              </p>
            </div>
          </li>
        ))}
      </ul>
      {hasOlder && (
        <button className="button" disabled={isLoadingOlder} onClick={() => void loadOlder()}>
          Show older
        </button>
      )}
    </>
  );
}

/**
 * The changes of the bots the user manages. The chosen bots are the `bot` search parameters; no
 * parameter means all of them, and a single empty `bot=` means none, which asks the server for
 * nothing.
 */
function BotsActivity() {
  const [searchParams, setSearchParams] = useSearchParams();
  const { data: bots, error, reload } = useLoad<MyBot[]>("/me/bots");

  if (error) return <p className="form-error">{error}</p>;
  if (!bots) return <p className="hint">Loading…</p>;
  if (bots.length === 0) {
    return (
      <p className="hint">
        You manage no bots yet. Make one in the <Link to="/settings/applications">application settings</Link>.
      </p>
    );
  }

  const botParams = searchParams.getAll("bot");
  // The ids of bots that are gone from the list are ignored.
  const chosenIds = bots.filter((bot) => botParams.length === 0 || botParams.includes(bot.id)).map((bot) => bot.id);
  const chooseIds = (ids: string[]) =>
    setSearchParams(
      (params) => {
        params.delete("bot");
        if (ids.length === 0) params.append("bot", "");
        if (ids.length < bots.length) ids.forEach((id) => params.append("bot", id));
        return params;
      },
      { replace: true },
    );
  const toggle = (botId: string) => chooseIds(chosenIds.includes(botId) ? chosenIds.filter((id) => id !== botId) : [...chosenIds, botId]);

  // All bots are asked for without naming them, so that a bot made later shows up as well.
  const botQuery = chosenIds.length === bots.length ? "" : chosenIds.map((id) => `&bot=${id}`).join("");
  return (
    <>
      <fieldset className="activity-bot-filter">
        <legend className="hint">Bots</legend>
        {bots.map((bot) => (
          <label key={bot.id}>
            <input type="checkbox" checked={chosenIds.includes(bot.id)} onChange={() => toggle(bot.id)} />
            <BotIcon color={bot.avatar_color} url={bot.avatar_url} size="sm" />
            {bot.name}
            {bot.team_name && <span className="hint">{bot.team_name}</span>}
          </label>
        ))}
      </fieldset>
      {chosenIds.length === 0 ? (
        <p className="hint">Choose a bot to see its changes.</p>
      ) : (
        <ActivityList
          path={`/me/activity?of=bots${botQuery}`}
          actorName={(item) => item.user_name ?? "A bot"}
          // A chosen bot was deleted, or its team role lost, since the list was loaded.
          onNotFound={reload}
          emptyHint="Nothing yet. The changes your bots make on boards you can read show up here."
        />
      )}
    </>
  );
}

/** The changes the user made on boards they can still read, or those of the bots they manage, newest first. */
export function ActivityPage() {
  const [searchParams, setSearchParams] = useSearchParams();
  const isBotsView = searchParams.get("view") === "bots";
  const showView = (view: "personal" | "bots") => setSearchParams(view === "bots" ? { view } : {}, { replace: true });

  return (
    <div className="stack">
      <h1>Activity</h1>
      <div className="activity-view-switch" role="group" aria-label="Whose changes">
        <button type="button" className={`button ${isBotsView ? "" : "primary"}`} aria-pressed={!isBotsView} onClick={() => showView("personal")}>
          Personal
        </button>
        <button type="button" className={`button ${isBotsView ? "primary" : ""}`} aria-pressed={isBotsView} onClick={() => showView("bots")}>
          Bots
        </button>
      </div>
      <OnlineOnly what="Your activity">
        {isBotsView ? (
          <BotsActivity />
        ) : (
          <ActivityList path="/me/activity" actorName={() => "You"} emptyHint="Nothing yet. The changes you make on boards show up here." />
        )}
      </OnlineOnly>
    </div>
  );
}
