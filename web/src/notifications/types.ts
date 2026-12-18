// Shapes of the notification API, see "Notifications" in docs/design.md.

import type { BotInfo } from "../components/Avatar";

export interface NotificationTarget {
  id: string;
  title: string;
  /** The reference of a card, like LT-42. */
  ref?: string;
}

export interface NotificationEntry {
  id: number;
  /** The activity kind, such as comment_added. */
  kind: string;
  /** Why the user got it. */
  reason: "mention" | "added" | "due" | "chat" | "watching";
  is_read: boolean;
  created_at: string;
  /** Null for system notifications such as a due date coming up. */
  actor: { id: string; name: string; avatar_color: string; avatar_url: string | null; bot?: BotInfo | null } | null;
  card: NotificationTarget | null;
  board: NotificationTarget | null;
  team: NotificationTarget | null;
  /** The list a card was moved to. */
  to_list: NotificationTarget | null;
  /** The chat channel of a chat mention or chat message. */
  channel_id: string | null;
  data: Record<string, unknown>;
}

export interface NotificationPage {
  notifications: NotificationEntry[];
  has_more: boolean;
}

/** What the stream sends for a new notification. */
export interface NotificationFrame {
  /** The number of unread notifications including the new one. */
  unread: number;
  notification: NotificationEntry;
}

export interface NotificationSettings {
  watch_created_boards: boolean;
  watch_created_cards: boolean;
  watch_cards_added_to: boolean;
  /** Master switch of the desktop notifications; off until the user turns it on. */
  browser_notifications: boolean;
  browser_chat_messages: boolean;
  browser_mentions: boolean;
  browser_card_updates: boolean;
  browser_added: boolean;
  browser_due_soon: boolean;
  /** Show them only while this tab is hidden. */
  browser_only_hidden: boolean;
  /** Whether push notifications carry the text; off, they only say that there is a new notification. */
  push_show_text: boolean;
  /** Mail copies: unread notifications by mail, in one digest. Off until the user turns them on. */
  mail_notifications: boolean;
  mail_mentions: boolean;
  mail_added: boolean;
  mail_due_soon: boolean;
  mail_card_updates: boolean;
  /** How long after a notification, and between two mails, the digest waits: 5, 10, 30 or 60. */
  mail_digest_minutes: number;
  /** The address of the account was confirmed by the link of a mail. */
  mail_confirmed: boolean;
  /** The mail server refused the address for good, which turned the copies off. */
  mail_refused: boolean;
  /** Mail is set up and the admin has not turned the digests off. */
  mail_available: boolean;
  /** The summary email is on. */
  daily_summary: boolean;
}

/** The names of the on/off switches among the notification settings. */
export type SwitchKey = { [Key in keyof NotificationSettings]: NotificationSettings[Key] extends boolean ? Key : never }[keyof NotificationSettings];
