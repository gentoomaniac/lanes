import { useEffect, useMemo, useState } from "react";
import { api } from "../api";
import { newestRequestPerKeyGuard } from "../newestRequest";
import { ChatComposer } from "./ChatComposer";
import { useChatEvents } from "./ChatProvider";
import { MessageItem } from "./MessageItem";
import { MessageScroller } from "./MessageScroller";
import { announceTyping, TypingIndicator } from "./TypingIndicator";
import type { ChatChannel, ChatMember, ChatMessage } from "./types";
import { useMessageHistory } from "./useMessageHistory";

/** Replaces the message with the same id; appends it if `append` and it is not there yet. */
function upsert(messages: ChatMessage[], message: ChatMessage, append: boolean): ChatMessage[] {
  if (messages.some((existing) => existing.id === message.id)) {
    return messages.map((existing) => (existing.id === message.id ? message : existing));
  }
  return append ? [...messages, message] : messages;
}

/** Messages of a channel, newest at the bottom; older ones load when scrolling up. */
export function ChannelView({ channel, onOpenThread }: { channel: ChatChannel; onOpenThread: (message: ChatMessage) => void }) {
  // Events for one message can overlap; the answer to the older fetch must not replace the newer.
  const beginMessageRequest = useMemo(newestRequestPerKeyGuard, [channel.id]);
  // A history page that was requested before a message was fetched on its own would replace
  // that message with older data.
  const { messages, hasMore, error, refresh, loadOlder, update, markRequest: markHistoryRequest } = useMessageHistory(
    `/chat/channels/${channel.id}/messages`,
    beginMessageRequest.since,
  );
  const [members, setMembers] = useState<ChatMember[]>([]);
  // The answer to a reaction is stale if the message or the whole history was fetched again since.
  const markMessageRequest = (messageId: string) => {
    const isMessageCurrent = beginMessageRequest.mark(messageId);
    const isHistoryCurrent = markHistoryRequest();
    return () => isMessageCurrent() && isHistoryCurrent();
  };

  useEffect(() => {
    setMembers([]);
    api.get<ChatMember[]>(`/chat/channels/${channel.id}/members`).then(setMembers, () => {});
  }, [channel.id]);

  useChatEvents((event) => {
    if (event.type === "resync") {
      void refresh(true);
    } else if (event.channel_id === channel.id && event.message_id) {
      // A reply changes the summary of its parent, which is what the channel shows of it.
      const shownId = event.parent_id ?? event.message_id;
      const isNewTopLevel = event.type === "message.created" && !event.parent_id;
      const isNewest = beginMessageRequest(shownId);
      api.get<ChatMessage>(`/chat/messages/${shownId}`).then(
        (message) => isNewest() && update((current) => upsert(current, message, isNewTopLevel)),
        () => {},
      );
    }
  });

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
            onChanged={(changed) => update((current) => upsert(current, changed, false))}
            markRequest={() => markMessageRequest(message.id)}
          />
        )}
      />
      <TypingIndicator key={channel.id} channelId={channel.id} members={members} newestMessage={messages.at(-1)} />
      {channel.can_write ? (
        <ChatComposer
          channelId={channel.id}
          onTyping={() => announceTyping(channel.id)}
          members={members}
          placeholder={`Message ${channel.name}`}
          onSubmit={async (body, fileIds) => {
            const sent = await api.post<ChatMessage>(`/chat/channels/${channel.id}/messages`, { body, file_ids: fileIds });
            update((current) => upsert(current, sent, true));
          }}
        />
      ) : (
        <p className="chat-note">You can read this channel but not write in it.</p>
      )}
    </>
  );
}
