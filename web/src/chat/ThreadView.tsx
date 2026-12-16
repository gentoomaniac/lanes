import { useCallback, useEffect, useMemo, useState } from "react";
import { api, errorMessage } from "../api";
import { newestRequestGuard } from "../newestRequest";
import { withOlderKept } from "../olderKept";
import { ChatComposer } from "./ChatComposer";
import { useChatEvents } from "./ChatProvider";
import { MessageItem } from "./MessageItem";
import { MessageScroller } from "./MessageScroller";
import type { ChatChannel, ChatMember, ChatMessage, MessagePage } from "./types";

/** A message with its replies, and a composer for another reply. */
export function ThreadView({ channel, parentId }: { channel: ChatChannel; parentId: string }) {
  const [parent, setParent] = useState<ChatMessage | null>(null);
  const [thread, setThread] = useState<{ replies: ChatMessage[]; hasMore: boolean }>({ replies: [], hasMore: false });
  const [members, setMembers] = useState<ChatMember[]>([]);
  const [error, setError] = useState("");

  const beginThreadRequest = useMemo(newestRequestGuard, []);

  const reload = useCallback(async () => {
    const isNewest = beginThreadRequest();
    try {
      const [loadedParent, newest] = await Promise.all([
        api.get<ChatMessage>(`/chat/messages/${parentId}`),
        api.get<MessagePage>(`/chat/messages/${parentId}/replies`),
      ]);
      if (!isNewest()) return;
      setError("");
      setParent(loadedParent);
      // Older replies the user already loaded stay in front of the newest page.
      setThread((current) => {
        const replies = withOlderKept(current.replies, newest.messages);
        return { replies, hasMore: replies.length > newest.messages.length ? current.hasMore : newest.has_more };
      });
    } catch (problem) {
      if (isNewest()) setError(errorMessage(problem));
    }
  }, [parentId, beginThreadRequest]);

  useEffect(() => {
    setParent(null);
    setThread({ replies: [], hasMore: false });
    void reload();
    api.get<ChatMember[]>(`/chat/channels/${channel.id}/members`).then(setMembers, () => {});
  }, [reload, channel.id]);

  useChatEvents((event) => {
    if (event.type === "resync" || (event.channel_id === channel.id && (event.parent_id === parentId || event.message_id === parentId))) {
      void reload();
    }
  });

  // The message changed on this device: show it as it is, an event follows for the others.
  const replaceMessage = (changed: ChatMessage) => {
    if (changed.id === parentId) setParent(changed);
    else setThread((current) => ({ ...current, replies: current.replies.map((reply) => (reply.id === changed.id ? changed : reply)) }));
  };

  const loadOlder = async () => {
    const oldestReply = thread.replies[0];
    if (!oldestReply) return;
    const page = await api.get<MessagePage>(`/chat/messages/${parentId}/replies?before=${oldestReply.id}`);
    // An event refetch meanwhile may already hold some of them.
    setThread((current) => {
      const known = new Set(current.replies.map((reply) => reply.id));
      return { replies: [...page.messages.filter((reply) => !known.has(reply.id)), ...current.replies], hasMore: page.has_more };
    });
  };

  if (error) return <p className="chat-note form-error">{error}</p>;
  if (!parent) return <p className="chat-note">Loading…</p>;
  return (
    <>
      {/* Older replies load right below the message when the user scrolls up to it. */}
      <MessageScroller
        messages={[parent, ...thread.replies]}
        hasMore={thread.hasMore}
        onLoadOlder={loadOlder}
        renderMessage={(message) => (
          <MessageItem message={message} members={members} canWrite={channel.can_write} onChanged={replaceMessage} />
        )}
      />
      {channel.can_write && !parent.deleted ? (
        <ChatComposer
          members={members}
          placeholder="Reply"
          autoFocus
          onSubmit={async (body) => {
            await api.post(`/chat/channels/${channel.id}/messages`, { body, parent_id: parentId });
            await reload();
          }}
        />
      ) : (
        <p className="chat-note">You can read this thread but not reply.</p>
      )}
    </>
  );
}
