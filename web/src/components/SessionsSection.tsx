import { useCallback, useEffect, useState, type FormEvent } from "react";
import { api, errorMessage } from "../api";
import { formatDateTime } from "../board/dates";
import { useAction } from "../useAction";
import { useConfirm } from "./Confirm";
import { Dialog } from "./Dialog";
import { FormError } from "./FormError";

interface Session {
  id: string;
  device: string;
  created_ip: string;
  last_ip: string;
  auth_method: string;
  created_at: string;
  last_used_at: string | null;
  expires_at: string;
  current: boolean;
}

interface SessionsPage {
  sessions: Session[];
  next_cursor: string | null;
}

/** A push subscription from before sessions were recorded: no session ends it. */
interface LegacyDevice {
  id: string;
  label: string;
  created_at: string;
}

const METHOD_LABELS: Record<string, string> = { password: "Password", google: "Google", github: "GitHub", oidc: "Single sign-on" };

const methodLabel = (method: string) => METHOD_LABELS[method] ?? (method || "Unknown");

/** "5 minutes ago" for the list; the full time is in the title of the element that shows it. */
export function relativeTime(iso: string, now = Date.now()): string {
  const seconds = Math.round((new Date(iso).getTime() - now) / 1000);
  const units: [Intl.RelativeTimeFormatUnit, number][] = [
    ["day", 86_400],
    ["hour", 3_600],
    ["minute", 60],
  ];
  const format = new Intl.RelativeTimeFormat(undefined, { numeric: "auto" });
  for (const [unit, size] of units) {
    if (Math.abs(seconds) >= size) return format.format(Math.round(seconds / size), unit);
  }
  return "just now";
}

/**
 * The devices signed in to the account, with "Sign out" per device and "Sign out all other
 * devices". Ending a session needs the password confirmed recently; api.ts asks for it and retries.
 */
export function SessionsSection() {
  const confirm = useConfirm();
  const [sessions, setSessions] = useState<Session[] | null>(null);
  const [nextCursor, setNextCursor] = useState<string | null>(null);
  const [loadError, setLoadError] = useState("");
  const [lookupFailure, setLookupFailure] = useState<{ session: Session; message: string } | null>(null);
  const [ending, setEnding] = useState<{ session: Session; legacy: LegacyDevice[] } | null>(null);

  const load = useCallback(async (cursor?: string) => {
    try {
      const page = await api.get<SessionsPage>(`/me/sessions${cursor ? `?cursor=${encodeURIComponent(cursor)}` : ""}`);
      setSessions((shown) => (cursor && shown ? [...shown, ...page.sessions] : page.sessions));
      setNextCursor(page.next_cursor);
      setLoadError("");
    } catch (e) {
      setLoadError(errorMessage(e));
    }
  }, []);
  useEffect(() => void load(), [load]);

  const { run, error: actionError } = useAction(() => load());

  const endOne = async (session: Session, alsoPush: string[]) => {
    const query = alsoPush.map((id) => `also_push=${encodeURIComponent(id)}`).join("&");
    return run(() => api.delete(`/me/sessions/${session.id}${query && `?${query}`}`));
  };

  const signOut = async (session: Session) => {
    // Subscriptions without a session cannot be told apart from this device's: ask which to drop.
    // A list that could not be loaded is not an empty one: signing out then would skip the question.
    let devices: (LegacyDevice & { has_session: boolean })[];
    try {
      devices = await api.get("/me/push-subscriptions");
    } catch (e) {
      setLookupFailure({ session, message: errorMessage(e) });
      return;
    }
    setLookupFailure(null);
    const legacy = devices.filter((device) => !device.has_session);
    if (legacy.length > 0) setEnding({ session, legacy });
    else await endOne(session, []);
  };

  const signOutOthers = async () => {
    const confirmed = await confirm({
      title: "Sign out all other devices?",
      message: "Every other device is signed out at once, and push notifications on them stop. This device stays signed in.",
      confirmLabel: "Sign out other devices",
      danger: true,
    });
    if (confirmed) await run(() => api.post("/me/sessions/sign-out-others"));
  };

  const hasOthers = (sessions ?? []).some((session) => !session.current);

  return (
    <fieldset id="sessions" className="sessions">
      <legend>Sessions</legend>
      <div className="stack">
        <p className="hint">These devices are signed in to your account. “Last used” is precise to about 5 minutes.</p>
        {sessions && (
          <ul className="member-list">
            {sessions.map((session) => (
              <li key={session.id} className="member-row">
                <span className="member-name">
                  {session.device || "Unknown device"}
                  {session.current && <strong> This device</strong>}
                  <span className="hint">
                    {" "}
                    {methodLabel(session.auth_method)}, {session.last_ip || session.created_ip || "unknown address"}, signed in{" "}
                    <span title={formatDateTime(session.created_at)}>{relativeTime(session.created_at)}</span>, last used{" "}
                    <span title={formatDateTime(session.last_used_at ?? session.created_at)}>{relativeTime(session.last_used_at ?? session.created_at)}</span>
                  </span>
                </span>
                {!session.current && (
                  <button className="button" onClick={() => void signOut(session)}>
                    Sign out
                  </button>
                )}
              </li>
            ))}
          </ul>
        )}
        {nextCursor && (
          <div>
            <button className="button" onClick={() => void load(nextCursor)}>
              Show more
            </button>
          </div>
        )}
        {hasOthers && (
          <div>
            <button className="button" onClick={() => void signOutOthers()}>
              Sign out all other devices
            </button>
          </div>
        )}
        <FormError message={actionError || loadError} />
        {lookupFailure && (
          <div className="stack">
            <FormError message={`Could not check the notifications of this device: ${lookupFailure.message}`} />
            <div>
              <button className="button" onClick={() => void signOut(lookupFailure.session)}>
                Try again
              </button>
            </div>
          </div>
        )}
      </div>
      {ending && (
        <EndSessionDialog
          session={ending.session}
          legacy={ending.legacy}
          onClose={() => setEnding(null)}
          onEnd={async (alsoPush) => {
            setEnding(null);
            await endOne(ending.session, alsoPush);
          }}
        />
      )}
    </fieldset>
  );
}

/** Signing a device out when older push subscriptions exist: they may belong to it. */
function EndSessionDialog({ session, legacy, onClose, onEnd }: { session: Session; legacy: LegacyDevice[]; onClose: () => void; onEnd: (alsoPush: string[]) => Promise<void> }) {
  const [chosen, setChosen] = useState<Set<string>>(new Set());
  const toggle = (id: string) =>
    setChosen((current) => {
      const next = new Set(current);
      if (!next.delete(id)) next.add(id);
      return next;
    });
  const submit = (event: FormEvent) => {
    event.preventDefault();
    void onEnd([...chosen]);
  };

  return (
    <Dialog title="Sign out this device?" onClose={onClose} role="alertdialog" className="confirm-dialog">
      <form className="dialog-body stack" onSubmit={submit}>
        <h2>Sign out {session.device || "this device"}?</h2>
        <p>Push notifications set up on this device from now on stop with it. Older ones cannot be told apart, so you choose:</p>
        {legacy.map((device) => (
          <label key={device.id} className="picker-row">
            <input type="checkbox" checked={chosen.has(device.id)} onChange={() => toggle(device.id)} />
            Also remove notifications on this device: {device.label}, since {formatDateTime(device.created_at)}
          </label>
        ))}
        <div className="dialog-footer">
          <button type="button" className="button" onClick={onClose} autoFocus>
            Cancel
          </button>
          <button className="button danger-solid">Sign out</button>
        </div>
      </form>
    </Dialog>
  );
}
