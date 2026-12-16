import { useEffect, useState } from "react";
import { api } from "../api";
import { useChatEvents } from "./ChatProvider";
import type { ChatMember, ChatMessage } from "./types";
import { activeTypers, clearTyper, nextExpiryMs, pruneTypers, recordTyping, typingText, type Typers } from "./typing";

const PRUNE_SLACK_MS = 50;

interface TypingIndicatorProps {
  channelId: string;
  /** The thread to follow; without it the top level of the channel. */
  parentId?: string;
  members: ChatMember[];
  /** The newest message of the channel or thread: its author is no longer typing. */
  newestMessage?: ChatMessage;
}

/** Tells the other readers that the user is typing; a failure is not worth telling anybody. */
export function announceTyping(channelId: string, parentId?: string) {
  api.post(`/chat/channels/${channelId}/typing`, parentId ? { parent_id: parentId } : {}).catch(() => {});
}

/** "Name is typing…" under the messages, for the people who announced typing here recently. */
export function TypingIndicator({ channelId, parentId, members, newestMessage }: TypingIndicatorProps) {
  const [typers, setTypers] = useState<Typers>({});

  useChatEvents((event) => {
    if (event.type === "resync") {
      setTypers({});
    } else if (event.type === "typing" && event.user_id && event.channel_id === channelId && event.parent_id === parentId) {
      setTypers((current) => recordTyping(current, event.user_id!, Date.now()));
    }
  });

  const newestId = newestMessage?.id;
  const newestAuthorId = newestMessage?.user_id;
  useEffect(() => {
    if (newestAuthorId) setTypers((current) => clearTyper(current, newestAuthorId));
  }, [newestId, newestAuthorId]);

  // Nothing arrives when somebody stops typing, so the notices are dropped when they run out.
  useEffect(() => {
    const expiresAtMs = nextExpiryMs(typers);
    if (expiresAtMs === null) return;
    // A little late, so that the notice has surely run out when it is dropped.
    const timer = setTimeout(() => setTypers((current) => pruneTypers(current, Date.now())), Math.max(0, expiresAtMs - Date.now()) + PRUNE_SLACK_MS);
    return () => clearTimeout(timer);
  }, [typers]);

  const names = activeTypers(typers, Date.now()).map((userId) => members.find((member) => member.id === userId)?.name ?? "Someone");
  return (
    <p className="chat-typing" aria-live="polite">
      {typingText(names)}
    </p>
  );
}
