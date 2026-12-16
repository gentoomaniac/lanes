import { useEffect, useState } from "react";
import { api } from "../api";
import { Icon } from "../components/Icon";
import { announceRead } from "../notifications/readMarks";
import { ChannelView } from "./ChannelView";
import { ChatProvider, useChat } from "./ChatProvider";
import { ThreadView } from "./ThreadView";
import type { ChatChannel, ChatMessage } from "./types";
import "./chat.css";

function UnreadBadge({ unread, mentions }: { unread: number; mentions: number }) {
  if (unread === 0) return null;
  const title = mentions > 0 ? `${unread} unread, ${mentions} mentioning you` : `${unread} unread`;
  return (
    <span className={`chat-badge ${mentions > 0 ? "mention" : ""}`} title={title}>
      {unread > 99 ? "99+" : unread}
    </span>
  );
}

function ChannelList() {
  const { channels, selectChannel } = useChat();
  if (!channels) return <p className="chat-note">Loading…</p>;
  if (channels.length === 0) return <p className="chat-note">No channels yet. Join a team or a board to chat.</p>;
  return (
    <ul className="chat-channels">
      {channels.map((channel) => (
        <li key={channel.id}>
          <button type="button" className="chat-channel" onClick={() => selectChannel(channel.id)}>
            <Icon name={channel.kind === "team" ? "team" : "comment"} />
            <span className="chat-channel-name">
              {channel.name}
              {channel.team_name && <small>{channel.team_name}</small>}
            </span>
            <UnreadBadge unread={channel.unread} mentions={channel.unread_mentions} />
          </button>
        </li>
      ))}
    </ul>
  );
}

function ChatPanel() {
  const { isOpen, setIsOpen, activeChannel, selectChannel, refreshChannels } = useChat();
  const [thread, setThread] = useState<ChatMessage | null>(null);

  useEffect(() => setThread(null), [activeChannel?.id]);

  // Whatever arrives in the channel the user is looking at is read at once.
  const unread = activeChannel?.unread ?? 0;
  const activeId = activeChannel?.id;
  useEffect(() => {
    if (!isOpen || !activeId || unread === 0) return;
    api.put(`/chat/channels/${activeId}/read`).then(() => {
      refreshChannels();
      announceRead("changed"); // the server read the channel's notifications too
    }, () => {});
  }, [isOpen, activeId, unread, refreshChannels]);

  const back = () => (thread ? setThread(null) : selectChannel(null));
  const title = thread ? "Thread" : (activeChannel?.name ?? "Chat");
  const subtitle = thread ? activeChannel?.name : activeChannel?.team_name;

  return (
    <section className="chat-panel" aria-label="Chat" hidden={!isOpen}>
      <header className="chat-header">
        {activeChannel && (
          <button type="button" className="icon-button" title="Back" aria-label="Back" onClick={back}>
            <Icon name="back" size={18} />
          </button>
        )}
        <h2>
          {title}
          {subtitle && <small>{subtitle}</small>}
        </h2>
        <button type="button" className="icon-button" title="Close chat" aria-label="Close chat" onClick={() => setIsOpen(false)}>
          <Icon name="close" size={18} />
        </button>
      </header>
      {isOpen && <ChatPanelBody channel={activeChannel} thread={thread} onOpenThread={setThread} />}
    </section>
  );
}

function ChatPanelBody({ channel, thread, onOpenThread }: { channel: ChatChannel | null; thread: ChatMessage | null; onOpenThread: (message: ChatMessage) => void }) {
  if (!channel) return <ChannelList />;
  if (thread) return <ThreadView key={thread.id} channel={channel} parentId={thread.id} />;
  return <ChannelView key={channel.id} channel={channel} onOpenThread={onOpenThread} />;
}

function ChatRail() {
  const { isOpen, setIsOpen, unread, unreadMentions } = useChat();
  return (
    <aside className="chat-rail">
      <button type="button" className="chat-rail-button" title="Chat" aria-label="Chat" aria-expanded={isOpen} onClick={() => setIsOpen(!isOpen)}>
        <Icon name="comment" size={20} />
        <UnreadBadge unread={unread} mentions={unreadMentions} />
      </button>
    </aside>
  );
}

/** The chat for logged-in users: a rail on the right edge and a panel that opens next to it. */
export function ChatDock() {
  return (
    <ChatProvider>
      <ChatPanel />
      <ChatRail />
    </ChatProvider>
  );
}
