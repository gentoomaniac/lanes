import { useState } from "react";
import { api, errorMessage } from "../api";
import { Avatar, botLabel } from "../components/Avatar";
import { FormError } from "../components/FormError";
import { Icon } from "../components/Icon";
import { useSession } from "../session";
import { ChatComposer } from "./ChatComposer";
import { MessageFiles } from "./ChatFiles";
import { MessageBody } from "./MessageBody";
import { formatAgo, formatTime } from "./time";
import type { ChatMember, ChatMessage } from "./types";
import { useConfirm } from "../components/Confirm";
import { ReactionBar } from "../reactions/ReactionBar";

interface MessageItemProps {
  message: ChatMessage;
  members: ChatMember[];
  canWrite: boolean;
  /** Given in the channel, where a message shows its replies; replies are not threads. */
  onOpenThread?: (message: ChatMessage) => void;
  /** Called with the message as the server has it after an edit or a delete, and with its reactions as they are expected to be while one is being changed. */
  onChanged: (message: ChatMessage) => void;
  /** The mark of the guard that orders the refetches of this message, see ReactionBar. */
  markRequest?: () => () => boolean;
}

export function MessageItem({ message, members, canWrite, onOpenThread, onChanged, markRequest }: MessageItemProps) {
  const { user } = useSession();
  const [isEditing, setIsEditing] = useState(false);
  const [error, setError] = useState("");
  const confirm = useConfirm();
  const isOwn = message.user_id === user?.id;
  const canChange = isOwn && canWrite && !message.deleted;

  const remove = async () => {
    const confirmed = await confirm({ title: "Delete message?", message: "This message is removed for everyone.", confirmLabel: "Delete message", danger: true });
    if (!confirmed) return;
    try {
      await api.delete(`/chat/messages/${message.id}`);
      onChanged({ ...message, body: "", deleted: true });
    } catch (problem) {
      setError(errorMessage(problem));
    }
  };

  return (
    <div className="chat-message">
      <Avatar name={message.user_name} color={message.avatar_color} url={message.avatar_url} size="sm" bot={message.bot} />
      <div className="chat-message-main">
        <div className="chat-message-head">
          <strong>{botLabel(message.user_name, message.bot)}</strong>
          <time dateTime={message.created_at} title={new Date(message.created_at).toLocaleString()}>
            {formatTime(message.created_at)}
          </time>
          {message.edited_at && !message.deleted && <span className="chat-message-edited">(edited)</span>}
        </div>
        {message.deleted ? (
          <p className="chat-message-deleted">message deleted</p>
        ) : isEditing ? (
          <ChatComposer
            channelId={message.channel_id}
            members={members}
            placeholder="Edit message"
            initial={{ body: message.body, refs: message.refs, files: (message.files ?? []).filter((file) => !file.is_deleted) }}
            autoFocus
            onSubmit={async (body, fileIds) => {
              onChanged(await api.patch<ChatMessage>(`/chat/messages/${message.id}`, { body, file_ids: fileIds }));
              setIsEditing(false);
            }}
            onFileRemoved={(removed) => onChanged({ ...message, files: (message.files ?? []).map((file) => (file.id === removed.id ? { ...file, is_deleted: true, size_bytes: 0 } : file)) })}
            onCancel={() => setIsEditing(false)}
          />
        ) : (
          <>
            {message.body && <MessageBody body={message.body} refs={message.refs} />}
            <MessageFiles files={message.files ?? []} />
          </>
        )}
        {!message.deleted && (
          <ReactionBar path={`/chat/messages/${message.id}`} reactions={message.reactions ?? []} canReact={canWrite} onChange={(reactions) => onChanged({ ...message, reactions })} markRequest={markRequest} />
        )}
        <FormError message={error} />
        {onOpenThread && message.reply_count > 0 && (
          <button type="button" className="chat-thread-link" onClick={() => onOpenThread(message)}>
            {message.reply_count} {message.reply_count === 1 ? "reply" : "replies"}
            {message.last_reply_at && <span> · last reply {formatAgo(message.last_reply_at)}</span>}
          </button>
        )}
      </div>
      {!isEditing && !message.deleted && (
        <div className="chat-message-actions">
          {onOpenThread && canWrite && (
            <button type="button" className="icon-button" title="Reply in thread" aria-label="Reply in thread" onClick={() => onOpenThread(message)}>
              <Icon name="reply" />
            </button>
          )}
          {canChange && (
            <>
              <button type="button" className="icon-button" title="Edit message" aria-label="Edit message" onClick={() => setIsEditing(true)}>
                <Icon name="edit" />
              </button>
              <button type="button" className="icon-button" title="Delete message" aria-label="Delete message" onClick={() => void remove()}>
                <Icon name="trash" />
              </button>
            </>
          )}
        </div>
      )}
    </div>
  );
}
