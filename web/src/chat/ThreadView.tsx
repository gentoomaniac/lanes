import { useCallback, useEffect, useMemo, useState } from "react";
import { api, errorMessage } from "../api";
import { newestRequestGuard } from "../newestRequest";
import { ChatComposer } from "./ChatComposer";
import { useChatEvents } from "./ChatProvider";
import { MessageItem } from "./MessageItem";
import { MessageScroller } from "./MessageScroller";
import type { ChatChannel, ChatMember, ChatMessage } from "./types";

/** A message with its replies, and a composer for another reply. */
export function ThreadView({ channel, parentId }: { channel: ChatChannel; parentId: string }) {
  const [parent, setParent] = useState<ChatMessage | null>(null);
  const [replies, setReplies] = useState<ChatMessage[]>([]);
  const [members, setMembers] = useState<ChatMember[]>([]);
  const [error, setError] = useState("");

  const beginThreadRequest = useMemo(newestRequestGuard, []);

  const reload = useCallback(async () => {
    const isNewest = beginThreadRequest();
    try {
      const [loadedParent, loadedReplies] = await Promise.all([
        api.get<ChatMessage>(`/chat/messages/${parentId}`),
        api.get<ChatMessage[]>(`/chat/messages/${parentId}/replies`),
      ]);
      if (!isNewest()) return;
      setParent(loadedParent);
      setReplies(loadedReplies);
    } catch (problem) {
      if (isNewest()) setError(errorMessage(problem));
    }
  }, [parentId, beginThreadRequest]);

  useEffect(() => {
    setParent(null);
    setReplies([]);
    void reload();
    api.get<ChatMember[]>(`/chat/channels/${channel.id}/members`).then(setMembers, () => {});
  }, [reload, channel.id]);

  useChatEvents((event) => {
    if (event.type === "resync" || (event.channel_id === channel.id && (event.parent_id === parentId || event.message_id === parentId))) {
      void reload();
    }
  });

  if (error) return <p className="chat-note form-error">{error}</p>;
  if (!parent) return <p className="chat-note">Loading…</p>;
  return (
    <>
      <MessageScroller
        messages={[parent, ...replies]}
        renderMessage={(message) => (
          <MessageItem message={message} members={members} canWrite={channel.can_write} onChanged={() => void reload()} />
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
