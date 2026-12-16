import { useEffect, useMemo, useState } from "react";
import { api, errorMessage } from "../api";
import { newestRequestPerKeyGuard } from "../newestRequest";
import { ChatComposer } from "./ChatComposer";
import { useChatEvents } from "./ChatProvider";
import { MessageItem } from "./MessageItem";
import { MessageScroller } from "./MessageScroller";
import type { ChatChannel, ChatMember, ChatMessage, MessagePage } from "./types";

/** Replaces the message with the same id; appends it if `append` and it is not there yet. */
function upsert(messages: ChatMessage[], message: ChatMessage, append: boolean): ChatMessage[] {
  if (messages.some((existing) => existing.id === message.id)) {
    return messages.map((existing) => (existing.id === message.id ? message : existing));
  }
  return append ? [...messages, message] : messages;
}

/** Messages of a channel, newest at the bottom; older ones load when scrolling up. */
export function ChannelView({ channel, onOpenThread }: { channel: ChatChannel; onOpenThread: (message: ChatMessage) => void }) {
  const [messages, setMessages] = useState<ChatMessage[] | null>(null);
  const [hasMore, setHasMore] = useState(false);
  const [members, setMembers] = useState<ChatMember[]>([]);
  const [error, setError] = useState("");
  const [reloads, setReloads] = useState(0);
  // Events for one message can overlap; the answer to the older fetch must not replace the newer.
  const beginMessageRequest = useMemo(newestRequestPerKeyGuard, [channel.id]);

  useEffect(() => {
    // A slow answer for the channel or state we left must not replace the current one.
    let isStale = false;
    setError("");
    api.get<MessagePage>(`/chat/channels/${channel.id}/messages`).then(
      (page) => {
        if (isStale) return;
        setMessages(page.messages);
        setHasMore(page.has_more);
      },
      (problem) => !isStale && setError(errorMessage(problem)),
    );
    return () => {
      isStale = true;
    };
  }, [channel.id, reloads]);

  useEffect(() => {
    setMessages(null);
    setMembers([]);
    api.get<ChatMember[]>(`/chat/channels/${channel.id}/members`).then(setMembers, () => {});
  }, [channel.id]);

  useChatEvents((event) => {
    if (event.type === "resync") {
      setReloads((count) => count + 1);
    } else if (event.channel_id === channel.id && event.message_id) {
      // A reply changes the summary of its parent, which is what the channel shows of it.
      const shownId = event.parent_id ?? event.message_id;
      const isNewTopLevel = event.type === "message.created" && !event.parent_id;
      const isNewest = beginMessageRequest(shownId);
      api.get<ChatMessage>(`/chat/messages/${shownId}`).then(
        (message) => isNewest() && setMessages((current) => current && upsert(current, message, isNewTopLevel)),
        () => {},
      );
    }
  });

  const loadOlder = async () => {
    const oldest = messages?.[0];
    if (!oldest) return;
    const page = await api.get<MessagePage>(`/chat/channels/${channel.id}/messages?before=${oldest.id}`);
    setMessages((current) => [...page.messages, ...(current ?? [])]);
    setHasMore(page.has_more);
  };

  if (error) return <p className="chat-note form-error">{error}</p>;
  if (!messages) return <p className="chat-note">Loading…</p>;
  return (
    <>
      <MessageScroller
        messages={messages}
        hasMore={hasMore}
        onLoadOlder={loadOlder}
        header={messages.length === 0 ? <p className="chat-note">No messages yet.</p> : undefined}
        renderMessage={(message) => (
          <MessageItem
            message={message}
            members={members}
            canWrite={channel.can_write}
            onOpenThread={onOpenThread}
            onChanged={(changed) => setMessages((current) => current && upsert(current, changed, false))}
          />
        )}
      />
      {channel.can_write ? (
        <ChatComposer
          members={members}
          placeholder={`Message ${channel.name}`}
          onSubmit={async (body) => {
            const sent = await api.post<ChatMessage>(`/chat/channels/${channel.id}/messages`, { body });
            setMessages((current) => current && upsert(current, sent, true));
          }}
        />
      ) : (
        <p className="chat-note">You can read this channel but not write in it.</p>
      )}
    </>
  );
}
