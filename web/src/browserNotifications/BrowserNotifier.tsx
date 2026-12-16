import { useEffect, useRef, useState } from "react";
import { useNavigate } from "react-router";
import { api } from "../api";
import type { ChatChannel, ChatEvent, ChatMessage } from "../chat/types";
import { keepOpenWhenHidden, observeFrames } from "../liveEvents";
import { OPEN_CHAT_EVENT } from "../notifications/NotificationBell";
import type { NotificationSettings } from "../notifications/types";
import { useSession } from "../session";
import { electLeader } from "./leader";
import { isMentioned, isWanted, kindOfEntry, plainChatBody, textOfEntry, type NotificationText } from "./policy";
import { canShowNotifications, SETTINGS_CHANNEL } from "./support";

const isTabHidden = () => document.visibilityState === "hidden";

/**
 * Shows the notification and chat frames of the stream as desktop notifications, in the one tab
 * that leads (see leader.ts). Renders nothing. See "Browser notifications" in docs/design.md.
 */
export function BrowserNotifier() {
  const { user } = useSession();
  const navigate = useNavigate();
  const [settings, setSettings] = useState<NotificationSettings | null>(null);
  const [isLeader, setIsLeader] = useState(false);
  const isOn = canShowNotifications() && !!settings?.browser_notifications;

  useEffect(() => {
    if (!canShowNotifications()) return;
    api.get<NotificationSettings>("/me/notification-settings").then(setSettings, () => {});
    const channel = new BroadcastChannel(SETTINGS_CHANNEL);
    channel.onmessage = (message) => setSettings(message.data);
    return () => channel.close();
  }, []);

  useEffect(() => (isOn ? electLeader(navigator.locks, setIsLeader) : undefined), [isOn]);
  useEffect(() => {
    keepOpenWhenHidden(isLeader);
    return () => keepOpenWhenHidden(false);
  }, [isLeader]);

  // The listener below outlives renders, so it reads the latest of these.
  const latest = useRef({ settings, navigate, userId: user?.id });
  useEffect(() => {
    latest.current = { settings, navigate, userId: user?.id };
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

    const showChatMessage = async (event: ChatEvent) => {
      const { settings, userId } = latest.current;
      if (event.type !== "message.created" || !event.message_id || !settings || !userId) return;
      if (!isWanted(settings, "chat_message", isTabHidden())) return;
      try {
        const message = await api.get<ChatMessage>(`/chat/messages/${event.message_id}`);
        // A message that mentions the user also comes as a notification frame, which shows it.
        if (message.user_id === userId || isMentioned(message.body, userId)) return;
        const channels = await api.get<ChatChannel[]>("/chat/channels");
        const channelName = channels.find((channel) => channel.id === message.channel_id)?.name;
        show(
          {
            title: channelName ? `${message.user_name} in ${channelName}` : message.user_name,
            body: plainChatBody(message.body, message.refs.users, message.refs.cards),
            path: null,
            channelId: message.channel_id,
          },
          `chat-${message.id}`,
        );
      } catch {
        // The message is gone or unreadable; nothing to announce.
      }
    };

    return observeFrames((frame) => {
      const { settings } = latest.current;
      if (!settings) return;
      if (frame.kind === "chat") {
        void showChatMessage(frame.event);
        return;
      }
      const entry = frame.frame.notification;
      if (isWanted(settings, kindOfEntry(entry), isTabHidden(), entry.kind === "chat_mentioned")) {
        show(textOfEntry(entry), `notification-${entry.id}`);
      }
    });
  }, [isLeader]);

  return null;
}
