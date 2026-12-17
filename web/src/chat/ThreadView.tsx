import { useCallback, useEffect, useMemo, useState } from "react";
import { api, errorMessage } from "../api";
import { newestRequestGuard } from "../newestRequest";
import { ChatComposer } from "./ChatComposer";
import { useChatEvents } from "./ChatProvider";
import { MessageItem } from "./MessageItem";
import { MessageScroller } from "./MessageScroller";
import { announceTyping, TypingIndicator } from "./TypingIndicator";
import type { ChatChannel, ChatMember, ChatMessage } from "./types";
import { useMessageHistory } from "./useMessageHistory";

/** A message with its replies, and a composer for another reply. */
export function ThreadView({ channel, parentId }: { channel: ChatChannel; parentId: string }) {
  const [parent, setParent] = useState<ChatMessage | null>(null);
  const [parentError, setParentError] = useState("");
  const { messages: replies, hasMore, error: repliesError, refresh: refreshReplies, loadOlder, update, markRequest: markRepliesRequest } = useMessageHistory(`/chat/messages/${parentId}/replies`);
  const [members, setMembers] = useState<ChatMember[]>([]);
  const beginParentRequest = useMemo(newestRequestGuard, []);

  const refreshParent = useCallback(async () => {
    const isNewest = beginParentRequest();
    try {
      const loaded = await api.get<ChatMessage>(`/chat/messages/${parentId}`);
      if (!isNewest()) return;
      setParentError("");
      setParent(loaded);
    } catch (problem) {
      if (isNewest()) setParentError(errorMessage(problem));
    }
  }, [parentId, beginParentRequest]);

  const reload = useCallback((isResync = false) => Promise.all([refreshParent(), refreshReplies(isResync)]), [refreshParent, refreshReplies]);

  useEffect(() => {
    setParent(null);
    setParentError("");
    void refreshParent();
  }, [refreshParent]);

  useEffect(() => {
    api.get<ChatMember[]>(`/chat/channels/${channel.id}/members`).then(setMembers, () => {});
  }, [channel.id]);

  useChatEvents((event) => {
    if (event.type === "typing") return;
    if (event.type === "resync" || (event.channel_id === channel.id && (event.parent_id === parentId || event.message_id === parentId))) {
      void reload(event.type === "resync");
    }
  });

  // The message changed on this device: show it as it is, an event follows for the others.
  const replaceMessage = (changed: ChatMessage) => {
    if (changed.id === parentId) setParent(changed);
    else update((current) => current.map((reply) => (reply.id === changed.id ? changed : reply)));
  };

  const error = parentError || repliesError;
  if (error) return <p className="chat-note form-error">{error}</p>;
  if (!parent || !replies) return <p className="chat-note">Loading…</p>;
  return (
    <>
      {/* Older replies load right below the message when the user scrolls up to it. */}
      <MessageScroller
        messages={[parent, ...replies]}
        hasMore={hasMore}
        onLoadOlder={loadOlder}
        renderMessage={(message) => (
          <MessageItem
            message={message}
            members={members}
            canWrite={channel.can_write}
            onChanged={replaceMessage}
            markRequest={message.id === parentId ? beginParentRequest.mark : markRepliesRequest}
          />
        )}
      />
      <TypingIndicator key={parentId} channelId={channel.id} parentId={parentId} members={members} newestMessage={replies.at(-1)} />
      {channel.can_write && !parent.deleted ? (
        <ChatComposer
          channelId={channel.id}
          onTyping={() => announceTyping(channel.id, parentId)}
          members={members}
          placeholder="Reply"
          autoFocus
          onSubmit={async (body, fileIds) => {
            await api.post(`/chat/channels/${channel.id}/messages`, { body, parent_id: parentId, file_ids: fileIds });
            void reload();
          }}
        />
      ) : (
        <p className="chat-note">You can read this thread but not reply.</p>
      )}
    </>
  );
}
