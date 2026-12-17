import { useEffect, useRef, useState } from "react";
import { useNavigate } from "react-router";
import { keepOpenWhenHidden, observeFrames } from "../liveEvents";
import { OPEN_CHAT_EVENT } from "../notifications/NotificationBell";
import type { NotificationSettings } from "../notifications/types";
import { isWorkerNotifying } from "../push/pushLogic";
import { refreshPush, usePushState } from "../push/pushStore";
import { useLoad } from "../useLoad";
import { electLeader } from "./leader";
import { isWanted, kindOfEntry, textOfEntry, type NotificationText } from "./policy";
import { canShowNotifications, SETTINGS_CHANNEL } from "./support";

const isTabHidden = () => document.visibilityState === "hidden";

/**
 * Shows the notification frames of the stream as desktop notifications, in the one tab
 * that leads (see leader.ts). Renders nothing. See "Browser notifications" in docs/design.md.
 */
export function BrowserNotifier() {
  const navigate = useNavigate();
  const { data: settings, setData: setSettings } = useLoad<NotificationSettings>(canShowNotifications() ? "/me/notification-settings" : null);
  const [isLeader, setIsLeader] = useState(false);
  const pushState = usePushState();
  const isOn = canShowNotifications() && !!settings?.browser_notifications;

  useEffect(() => {
    if (!canShowNotifications()) return;
    const channel = new BroadcastChannel(SETTINGS_CHANNEL);
    channel.onmessage = (message) => setSettings(message.data);
    return () => channel.close();
  }, [setSettings]);

  useEffect(() => (isOn ? electLeader(navigator.locks, setIsLeader) : undefined), [isOn]);
  useEffect(() => {
    keepOpenWhenHidden(isLeader);
    return () => keepOpenWhenHidden(false);
  }, [isLeader]);

  // Once per page load, and before any decision about the notifications: whether the service worker
  // shows them for this browser is only known after the server has confirmed its subscription.
  useEffect(() => {
    void refreshPush();
  }, []);

  // A click on a push notification focuses this window and says where to go.
  useEffect(() => {
    if (!("serviceWorker" in navigator)) return;
    const open = (event: MessageEvent) => {
      if (event.data?.type !== "open") return;
      if (event.data.channel_id) window.dispatchEvent(new CustomEvent(OPEN_CHAT_EVENT, { detail: event.data.channel_id }));
      else if (typeof event.data.url === "string") navigate(event.data.url);
    };
    navigator.serviceWorker.addEventListener("message", open);
    return () => navigator.serviceWorker.removeEventListener("message", open);
  }, [navigate]);

  // The listener below outlives renders, so it reads the latest of these.
  const latest = useRef({ settings, navigate, isWorkerNotifying: isWorkerNotifying(pushState) });
  useEffect(() => {
    latest.current = { settings, navigate, isWorkerNotifying: isWorkerNotifying(pushState) };
  });

  useEffect(() => {
    if (!isLeader) return;

    const show = (text: NotificationText, tag: string) => {
      if (Notification.permission !== "granted") return;
      const shown = new Notification(text.title, { body: text.body, tag, icon: "/icon-192.png" });
      shown.onclick = () => {
        shown.close();
        window.focus();
        if (text.path) latest.current.navigate(text.path);
        else window.dispatchEvent(new CustomEvent(OPEN_CHAT_EVENT, { detail: text.channelId }));
      };
    };

    return observeFrames((frame) => {
      const { settings, isWorkerNotifying } = latest.current;
      // With a subscription the server pushes, and the worker is this browser's only notifier.
      if (!settings || isWorkerNotifying) return;
      const entry = frame.notification;
      if (isWanted(settings, kindOfEntry(entry), isTabHidden(), entry.kind === "chat_mentioned")) {
        show(textOfEntry(entry), `notification-${entry.id}`);
      }
    });
  }, [isLeader]);

  return null;
}
