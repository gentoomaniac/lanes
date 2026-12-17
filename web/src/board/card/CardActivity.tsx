import { useEffect, useState } from "react";
import { api } from "../../api";
import { Avatar, botLabel } from "../../components/Avatar";
import { AutomationAvatar } from "../../components/AutomationAvatar";
import { MessageBody } from "../../chat/MessageBody";
import { useSession } from "../../session";
import type { ActivityItem, Attachment, CardDetail, Comment } from "../../types";
import { useAttempt, useBoard } from "../BoardContext";
import { formatDateTime } from "../dates";
import { useConfirm } from "../../components/Confirm";
import { EditRefs } from "../../components/editRefs";
import { onSubmitShortcut, withSubmitShortcut } from "../../components/submitShortcut";
import { useCardTokenPicker } from "../../components/useCardTokenPicker";
import { useActivityFeed } from "./useActivityFeed";
import { automationActorLabel, automationAuthorsMeta, describeChange } from "./describeChange";
import { AttachFilesButton, CommentFiles, isShownInText } from "./CommentFiles";
import { CommentEditor } from "./CommentEditor";
import { useCommentDrafts } from "./useCommentDrafts";
import { ReactionBar } from "../../reactions/ReactionBar";

interface CardActivityProps {
  card: CardDetail;
  setCard: (update: (card: CardDetail) => CardDetail) => void;
}

/** The card's comments and recorded changes, newest first, with the comment composer on top. */
export function CardActivity({ card, setCard }: CardActivityProps) {
  const { user } = useSession();
  const { kind, canEdit, view, subscribe, showError } = useBoard();
  const attempt = useAttempt();
  const confirm = useConfirm();
  const [newBody, setNewBody] = useState("");
  const [editingId, setEditingId] = useState<string | null>(null);
  const newDrafts = useCommentDrafts(card.id, setNewBody);
  const [newRefs] = useState(() => new EditRefs());
  // A bare card number is looked up on a board, which an inbox is not.
  const newTokens = useCardTokenPicker(setNewBody, kind === "inbox" ? "" : card.board_id, newRefs);

  const [onlyComments, setOnlyComments] = useState(false);
  const { items, hasOlder, isLoadingOlder, error, refresh, loadOlder, update: setItems, markRequest } = useActivityFeed<ActivityItem>(
    `/cards/${card.id}/activity${onlyComments ? "?only=comments" : ""}`,
  );

  useEffect(() => {
    if (error) showError(error.message);
  }, [error, showError]);

  // Changes made in other tabs, and the effects of our own, arrive as events for this card.
  useEffect(
    () =>
      subscribe((event) => {
        if (!event.card_id || event.card_id === card.id) void refresh();
      }),
    [subscribe, card.id, refresh],
  );

  const add = () =>
    attempt(async () => {
      await api.post<Comment>(`/cards/${card.id}/comments`, { body: newRefs.store(newBody.trim()), attachment_ids: newDrafts.draftIds });
      setCard((current) => ({ ...current, comment_count: current.comment_count + 1 }));
      setNewBody("");
      newDrafts.clear();
      await refresh();
    });

  const remove = (item: ActivityItem) =>
    attempt(async () => {
      const confirmed = await confirm({
        title: "Delete comment?",
        message: "This comment is deleted for good.",
        confirmLabel: "Delete comment",
        danger: true,
      });
      if (!confirmed) return;
      await api.delete(`/comments/${item.id}`);
      setItems((current) => current.filter((existing) => existing.id !== item.id));
      setCard((current) => ({ ...current, comment_count: current.comment_count - 1 }));
    });

  /** Asks, deletes a file of a comment or an upload a comment box still holds, then calls afterDelete. */
  const removeFile = (attachment: Attachment, afterDelete: () => void) =>
    attempt(async () => {
      const confirmed = await confirm({
        title: "Delete file?",
        message: `"${attachment.filename}" is deleted for good.`,
        confirmLabel: "Delete file",
        danger: true,
      });
      if (!confirmed) return;
      await api.delete(`/attachments/${attachment.id}`);
      afterDelete();
    });

  /** A deleted file stays in the comment as a placeholder. */
  const withDeletedFile = (item: ActivityItem, attachment: Attachment) => {
    const deleted = (files: Attachment[]) => files.map((file) => (file.id === attachment.id ? { ...file, is_deleted: true, size_bytes: 0 } : file));
    setItems((current) => current.map((existing) => (existing.id === item.id ? { ...existing, attachments: deleted(existing.attachments) } : existing)));
  };

  const addAfterUploads = newDrafts.uploads.afterUploads(() => {
    if (newBody.trim()) void add();
  });

  return (
    <div className="stack">
      {canEdit && user && (
        <div className="comment-new">
          <Avatar name={user.name} color={user.avatar_color} url={user.avatar_url} />
          <div className="stack grow">
            <textarea
              aria-label="Write a comment"
              placeholder="Write a comment…"
              rows={2}
              value={newBody}
              onChange={(e) => setNewBody(e.target.value)}
              {...newDrafts.uploads.fieldProps}
              {...newTokens.fieldProps}
              onKeyDown={(event) => newTokens.handleKeyDown(event) || onSubmitShortcut(addAfterUploads)(event)}
            />
            {newTokens.picker}
            {newDrafts.uploads.status}
            <CommentFiles attachments={newDrafts.drafts} onDelete={(draft) => void removeFile(draft, () => newDrafts.forget(draft.id))} />
            <div className="row">
              {newBody.trim() && (
                <button className="button primary" title={withSubmitShortcut("Save")} onClick={addAfterUploads}>
                  Save
                </button>
              )}
              <AttachFilesButton label="Attach files to the comment" onFiles={(files) => newDrafts.uploads.insertFiles(files)} />
            </div>
          </div>
        </div>
      )}
      {/* The server leaves the changes out for people who may not see them: nothing to toggle then. */}
      {(onlyComments || items.some((item) => item.kind !== "comment")) && (
        <label className="activity-filter">
          <input type="checkbox" checked={onlyComments} onChange={(e) => setOnlyComments(e.target.checked)} /> Comments only
        </label>
      )}
      {items.map((item) => {
        const automation = automationActorLabel(item, view);
        const author = automation ?? item.user_name ?? "Someone";
        const avatar = automation ? <AutomationAvatar title={automation} /> : <Avatar name={author} color={item.avatar_color ?? ""} url={item.avatar_url} bot={item.bot} />;
        if (item.kind !== "comment") {
          return (
            <div key={item.id} className="activity-entry">
              {avatar}
              <div className="grow">
                <strong>{botLabel(author, item.bot)}</strong> {describeChange(item, view)}
                <div className="hint">{[formatDateTime(item.created_at), automationAuthorsMeta(item)].filter(Boolean).join(" · ")}</div>
              </div>
            </div>
          );
        }
        return (
          <div key={item.id} className="comment">
            {avatar}
            <div className="grow">
              <div className="comment-meta">
                <strong>{botLabel(author, item.bot)}</strong> <span className="hint">{formatDateTime(item.created_at)}</span>
                {item.edited_at && <span className="hint"> (edited)</span>}
              </div>
              {editingId === item.id ? (
                <CommentEditor
                  item={item}
                  cardId={card.id}
                  onSaved={(updated) => {
                    setItems((current) =>
                      current.map((existing) => (existing.id === item.id ? { ...existing, body: updated.body, refs: updated.refs, edited_at: updated.edited_at, attachments: updated.attachments } : existing)),
                    );
                    setEditingId(null);
                  }}
                  onCancel={() => setEditingId(null)}
                  removeFile={(file, afterDelete) => void removeFile(file, afterDelete)}
                  onFileRemoved={(file) => withDeletedFile(item, file)}
                />
              ) : (
                <>
                  <div className="comment-body">
                    <MessageBody body={item.body ?? ""} refs={{ cards: item.refs ?? {}, users: {} }} className="" />
                  </div>
                  <CommentFiles
                    attachments={(item.attachments ?? []).filter((file) => !isShownInText(item.body ?? "", file))}
                    onDelete={user?.id === item.user_id && canEdit ? (file) => void removeFile(file, () => withDeletedFile(item, file)) : undefined}
                  />
                  {kind === "board" && (
                    <ReactionBar
                      path={`/comments/${item.id}`}
                      reactions={item.reactions ?? []}
                      canReact={canEdit}
                      onChange={(reactions) => setItems((current) => current.map((existing) => (existing.id === item.id ? { ...existing, reactions } : existing)))}
                      markRequest={markRequest}
                    />
                  )}
                  {user?.id === item.user_id && canEdit && (
                    <div className="comment-actions">
                      <button
                        className="link-button"
                        onClick={() => setEditingId(item.id)}
                      >
                        Edit
                      </button>
                      <button className="link-button" onClick={() => void remove(item)}>
                        Delete
                      </button>
                    </div>
                  )}
                </>
              )}
            </div>
          </div>
        );
      })}
      {hasOlder && (
        <button className="button" disabled={isLoadingOlder} onClick={() => void loadOlder()}>
          Show older activity
        </button>
      )}
    </div>
  );
}
