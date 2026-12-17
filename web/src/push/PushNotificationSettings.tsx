import { useEffect } from "react";
import { api } from "../api";
import { FormError } from "../components/FormError";
import { useConfirm } from "../components/Confirm";
import type { NotificationSettings } from "../notifications/types";
import { useAction } from "../useAction";
import { useLoad } from "../useLoad";
import type { PushState } from "./pushLogic";
import { disablePush, enablePush, refreshPush, usePushState } from "./pushStore";

const HTTPS_DOCS = "https://github.com/gentoomaniac/lanes/blob/main/docs/configuration.md#public-url-and-https";

/** A device of the list, as GET /api/me/push-subscriptions gives it. */
interface Device {
  id: string;
  label: string;
  created_at: string;
  last_success_at: string | null;
}

interface Props {
  settings: NotificationSettings | null;
  /** Saves the change and shows a failure itself. */
  change: (key: keyof NotificationSettings, value: boolean) => Promise<unknown>;
}

/** The "Push notifications" block of the Notifications fieldset: this browser, the account's devices and the text switch. */
export function PushNotificationSettings({ settings, change }: Props) {
  const state = usePushState();
  const { data: devices, reload: reloadDevices, error: loadError } = useLoad<Device[]>(state.kind === "disabled" || state.kind === "unsupported" ? null : "/me/push-subscriptions");
  const { run, error: actionError, isBusy } = useAction();
  const confirm = useConfirm();

  useEffect(() => {
    void refreshPush();
  }, []);
  // The list follows what this browser did (turning on or off adds or removes its row).
  const thisBrowserId = state.kind === "on" ? state.id : "";
  useEffect(() => {
    void reloadDevices();
  }, [thisBrowserId, reloadDevices]);

  if (state.kind === "disabled" || state.kind === "checking") return null;
  const isMasterOn = settings?.browser_notifications ?? false;

  const remove = (device: Device) =>
    run(async () => {
      if (device.id === thisBrowserId) {
        await disablePush();
      } else {
        const isConfirmed = await confirm({
          title: "Remove device",
          message: `${device.label} stops getting push notifications until push is turned on there again.`,
          confirmLabel: "Remove",
          danger: true,
        });
        if (!isConfirmed) return;
        await api.delete(`/me/push-subscriptions/${device.id}`);
      }
      await reloadDevices();
    });

  return (
    <div className="stack" id="push-notification-settings">
      <h3>Push notifications</h3>
      {state.kind === "unsupported" ? (
        <UnsupportedNote why={state.why} />
      ) : (
        <>
          <p className="hint">Push notifications reach this device when Lanes is closed. They follow the switches above and use the push service of your browser (Google, Mozilla, Apple or Microsoft), encrypted.</p>
          <ThisBrowser state={state} isMasterOn={isMasterOn} isBusy={isBusy} onTurnOn={() => void run(enablePush)} />
          {devices && devices.length > 0 && (
            <ul className="push-devices">
              {devices.map((device) => (
                <li key={device.id} className="row">
                  <span>
                    <strong>{device.label}</strong>
                    {device.id === thisBrowserId && <em> This browser</em>}
                    <span className="hint">
                      {" "}
                      Added {new Date(device.created_at).toLocaleDateString()}, last delivery {device.last_success_at ? new Date(device.last_success_at).toLocaleString() : "never"}
                    </span>
                  </span>
                  <button className="button" disabled={isBusy} onClick={() => void remove(device)}>
                    Remove
                  </button>
                </li>
              ))}
            </ul>
          )}
          <label className="picker-row">
            <input type="checkbox" checked={settings?.push_show_text ?? true} disabled={!settings} onChange={(event) => void change("push_show_text", event.target.checked)} /> Show the text of push notifications
          </label>
          <p className="hint">Without the text, a push only says that there is a new notification, so no card or board name shows on a lock screen.</p>
        </>
      )}
      <FormError message={actionError || loadError} />
    </div>
  );
}

function UnsupportedNote({ why }: { why: "insecure" | "browser" | "ios-home-screen" }) {
  if (why === "ios-home-screen") return <p className="hint">On iPhone and iPad, add Lanes to the Home Screen first (Share, then Add to Home Screen) and open it from there. Push notifications work only in that app.</p>;
  if (why === "insecure") {
    return (
      <p className="hint">
        Your browser only offers push notifications for pages served over HTTPS (or from localhost). Set up HTTPS, see{" "}
        <a href={HTTPS_DOCS} target="_blank" rel="noreferrer">
          Public URL and HTTPS
        </a>
        .
      </p>
    );
  }
  return <p className="hint">This browser does not offer push notifications.</p>;
}

const STATE_TEXT: Partial<Record<PushState["kind"], string>> = {
  on: "Push notifications are on in this browser.",
  removed: "Turned off from another device. Turn it on again to get push notifications here.",
  taken: "This browser's push subscription belongs to another account. Turn push notifications on to use it for yours.",
  denied: "Your browser blocks notifications from this site. Allow them in its site settings, then try again.",
  limit: "This account has 10 devices with push notifications. Remove one first.",
};

function ThisBrowser({ state, isMasterOn, isBusy, onTurnOn }: { state: PushState; isMasterOn: boolean; isBusy: boolean; onTurnOn: () => void }) {
  return (
    <div className="stack">
      {STATE_TEXT[state.kind] && <p className={state.kind === "on" ? "hint" : "form-error"}>{STATE_TEXT[state.kind]}</p>}
      {state.kind === "error" && <p className="form-error">{state.message}</p>}
      {state.kind !== "on" && (
        <>
          <button className="button" disabled={isBusy || !isMasterOn} onClick={onTurnOn}>
            Turn on push notifications in this browser
          </button>
          {!isMasterOn && <p className="hint">Turn on desktop notifications above first: it is the master switch of both.</p>}
        </>
      )}
    </div>
  );
}
