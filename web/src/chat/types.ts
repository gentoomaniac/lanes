// Shapes of the chat API, see "Chat" in docs/design.md.

import type { BotInfo } from "../components/Avatar";
import type { Reaction } from "../types";

export interface ChatChannel {
  id: string;
  kind: "team" | "board";
  team_id: string | null;
  board_id: string | null;
  /** The team's name or the board's title. */
  name: string;
  /** The team of a board channel. */
  team_name: string | null;
  can_write: boolean;
  unread: number;
  unread_mentions: number;
}

/** What the reader may know about the ids in a message body; a card they cannot read is null. */
export interface ChatRefs {
  cards: Record<string, { title: string; board_id: string } | null>;
  users: Record<string, { name: string; avatar_color: string; avatar_url: string | null; bot?: BotInfo | null }>;
}

/** A page of messages or replies, oldest first; `has_more` says that older ones exist. */
export interface MessagePage {
  messages: ChatMessage[];
  has_more: boolean;
}

/** A file of a message, or an unsent one (a draft of the sender). Downloaded from /api/chat/files/<id>. */
export interface ChatFile {
  id: string;
  filename: string;
  content_type: string;
  size_bytes: number;
  created_at: string;
  /** The uploader deleted the file: only the name and type are left, shown as a placeholder. */
  is_deleted: boolean;
}

export interface ChatMessage {
  id: string;
  channel_id: string;
  parent_id: string | null;
  user_id: string;
  user_name: string;
  avatar_color: string;
  avatar_url: string | null;
  /** Set for a bot: whose it is, shown as the owner's avatar with the bot's icon. */
  bot?: BotInfo | null;
  body: string;
  created_at: string;
  edited_at: string | null;
  deleted: boolean;
  reply_count: number;
  last_reply_at: string | null;
  refs: ChatRefs;
  reactions: Reaction[];
  files: ChatFile[];
}

export interface ChatMember {
  id: string;
  name: string;
  avatar_color: string;
  avatar_url: string | null;
  /** Set for a bot: whose it is, shown as the owner's avatar with the bot's icon. */
  bot?: BotInfo | null;
}

export interface ChatEvent {
  type: string;
  channel_id?: string;
  message_id?: string;
  parent_id?: string;
  /** Who is typing, in a typing event. */
  user_id?: string;
}
