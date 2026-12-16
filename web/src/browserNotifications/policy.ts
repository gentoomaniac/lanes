import { describe, entryPath } from "../notifications/describe.ts";
import type { NotificationEntry, NotificationSettings } from "../notifications/types";

// What a desktop notification is about and whether the user wants it; see "Browser
// notifications" in docs/design.md. Pure functions, so that they can be tested without a browser.

export type BrowserKind = "chat_message" | "mention" | "card_update" | "added" | "due_soon";

/** The switch of each kind in the settings. */
const KIND_SWITCHES: Record<BrowserKind, keyof NotificationSettings> = {
  chat_message: "browser_chat_messages",
  mention: "browser_mentions",
  card_update: "browser_card_updates",
  added: "browser_added",
  due_soon: "browser_due_soon",
};

/** The kind of a notification of the list. */
export function kindOfEntry(entry: NotificationEntry): BrowserKind {
  if (entry.reason === "mention") return "mention";
  if (entry.reason === "chat") return "chat_message";
  if (entry.reason === "due") return "due_soon";
  if (entry.reason === "added") return "added";
  return "card_update";
}

/** Whether to show a desktop notification of this kind now. A chat mention is also shown to someone who asked for all chat messages. */
export function isWanted(settings: NotificationSettings, kind: BrowserKind, isTabHidden: boolean, isChatMention = false): boolean {
  if (!settings.browser_notifications) return false;
  if (settings.browser_only_hidden && !isTabHidden) return false;
  return settings[KIND_SWITCHES[kind]] || (isChatMention && settings.browser_chat_messages);
}

export interface NotificationText {
  title: string;
  body: string;
  /** Where clicking leads: an app path, or null to open the chat of `channelId`. */
  path: string | null;
  channelId: string | null;
}

export function textOfEntry(entry: NotificationEntry): NotificationText {
  const { action, subject, suffix } = describe(entry);
  const boardSuffix = entry.board && entry.card ? ` (${entry.board.title})` : "";
  return {
    title: entry.actor?.name ?? "Lanes",
    body: [action, subject, suffix].filter(Boolean).join(" ") + boardSuffix,
    path: entryPath(entry),
    channelId: entry.channel_id,
  };
}
