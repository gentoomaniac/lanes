import { useState } from "react";
import { api } from "../../api";
import { Avatar } from "../../components/Avatar";
import { Markdown } from "../../components/Markdown";
import { useSession } from "../../session";
import type { CardDetail, Comment, CommentPage } from "../../types";
import { useAttempt, useBoard } from "../BoardContext";
import { formatDateTime } from "../dates";
import { useConfirm } from "../../components/Confirm";

interface CardCommentsProps {
  card: CardDetail;
  setCard: (update: (card: CardDetail) => CardDetail) => void;
}

export function CardComments({ card, setCard }: CardCommentsProps) {
  const { user } = useSession();
  const { canEdit } = useBoard();
  const attempt = useAttempt();
  const confirm = useConfirm();
  const [newBody, setNewBody] = useState("");
  const [editingId, setEditingId] = useState<string | null>(null);
  const [editBody, setEditBody] = useState("");

  const [isLoadingOlder, setIsLoadingOlder] = useState(false);
  const hasOlder = card.comments.length < card.comment_count;

  const replaceComment = (updated: Comment) => setCard((current) => ({ ...current, comments: current.comments.map((comment) => (comment.id === updated.id ? updated : comment)) }));

  const loadOlder = () =>
    attempt(async () => {
      setIsLoadingOlder(true);
      try {
        const oldest = card.comments[0];
        if (!oldest) return;
        const page = await api.get<CommentPage>(`/cards/${card.id}/comments?before=${oldest.id}`);
        // An event refetch meanwhile may already hold some of them.
        setCard((current) => {
          const known = new Set(current.comments.map((comment) => comment.id));
          return { ...current, comments: [...page.comments.filter((comment) => !known.has(comment.id)), ...current.comments] };
        });
      } finally {
        setIsLoadingOlder(false);
      }
    });

  const add = () =>
    attempt(async () => {
      const created = await api.post<Comment>(`/cards/${card.id}/comments`, { body: newBody.trim() });
      setCard((current) => ({ ...current, comments: [...current.comments, created], comment_count: current.comment_count + 1 }));
      setNewBody("");
    });

  const saveEdit = (comment: Comment) =>
    attempt(async () => {
      replaceComment(await api.patch<Comment>(`/comments/${comment.id}`, { body: editBody.trim() }));
      setEditingId(null);
    });

  const remove = (comment: Comment) =>
    attempt(async () => {
      const confirmed = await confirm({
        title: "Delete comment?",
        message: "This comment is deleted for good.",
        confirmLabel: "Delete comment",
        danger: true,
      });
      if (!confirmed) return;
      await api.delete(`/comments/${comment.id}`);
      setCard((current) => ({ ...current, comments: current.comments.filter((existing) => existing.id !== comment.id), comment_count: current.comment_count - 1 }));
    });

  return (
    <div className="stack">
      {canEdit && user && (
        <div className="comment-new">
          <Avatar name={user.name} color={user.avatar_color} url={user.avatar_url} />
          <div className="stack grow">
            <textarea aria-label="Write a comment" placeholder="Write a comment…" rows={2} value={newBody} onChange={(e) => setNewBody(e.target.value)} />
            {newBody.trim() && (
              <div>
                <button className="button primary" onClick={() => void add()}>
                  Save
                </button>
              </div>
            )}
          </div>
        </div>
      )}
      {[...card.comments].reverse().map((comment) => (
        <div key={comment.id} className="comment">
          <Avatar name={comment.user_name} color={comment.avatar_color} url={comment.avatar_url} />
          <div className="grow">
            <div className="comment-meta">
              <strong>{comment.user_name}</strong> <span className="hint">{formatDateTime(comment.created_at)}</span>
              {comment.edited_at && <span className="hint"> (edited)</span>}
            </div>
            {editingId === comment.id ? (
              <div className="stack">
                <textarea aria-label="Edit comment" rows={3} value={editBody} autoFocus onChange={(e) => setEditBody(e.target.value)} />
                <div className="row">
                  <button className="button primary" disabled={!editBody.trim()} onClick={() => void saveEdit(comment)}>
                    Save
                  </button>
                  <button className="button" onClick={() => setEditingId(null)}>
                    Cancel
                  </button>
                </div>
              </div>
            ) : (
              <>
                <div className="comment-body">
                  <Markdown source={comment.body} />
                </div>
                {user?.id === comment.user_id && canEdit && (
                  <div className="comment-actions">
                    <button
                      className="link-button"
                      onClick={() => {
                        setEditingId(comment.id);
                        setEditBody(comment.body);
                      }}
                    >
                      Edit
                    </button>
                    <button className="link-button" onClick={() => void remove(comment)}>
                      Delete
                    </button>
                  </div>
                )}
              </>
            )}
          </div>
        </div>
      ))}
      {hasOlder && (
        <button className="button" disabled={isLoadingOlder} onClick={() => void loadOlder()}>
          Show older comments
        </button>
      )}
    </div>
  );
}
