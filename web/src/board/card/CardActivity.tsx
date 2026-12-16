import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { api, errorMessage } from "../../api";
import { Avatar, botLabel } from "../../components/Avatar";
import { Markdown } from "../../components/Markdown";
import { newestRequestGuard } from "../../newestRequest";
import { useSession } from "../../session";
import type { ActivityItem, ActivityPage, CardDetail, Comment } from "../../types";
import { useAttempt, useBoard } from "../BoardContext";
import { formatDateTime } from "../dates";
import { useConfirm } from "../../components/Confirm";
import { onSubmitShortcut, withSubmitShortcut } from "../../components/submitShortcut";
import { olderFeed, refreshedFeed } from "./activityFeed";
import { describeChange } from "./describeChange";

interface CardActivityProps {
  card: CardDetail;
  setCard: (update: (card: CardDetail) => CardDetail) => void;
}

/** The card's comments and recorded changes, newest first, with the comment composer on top. */
export function CardActivity({ card, setCard }: CardActivityProps) {
  const { user } = useSession();
  const { canEdit, view, subscribe, showError } = useBoard();
  const attempt = useAttempt();
  const confirm = useConfirm();
  const [newBody, setNewBody] = useState("");
  const [editingId, setEditingId] = useState<string | null>(null);
  const [editBody, setEditBody] = useState("");

  const [items, setItems] = useState<ActivityItem[]>([]);
  const [hasOlder, setHasOlder] = useState(false);
  const [onlyComments, setOnlyComments] = useState(false);
  const [isLoadingOlder, setIsLoadingOlder] = useState(false);
  const beginRequest = useMemo(newestRequestGuard, []);
  const feedPath = `/cards/${card.id}/activity${onlyComments ? "?only=comments" : ""}`;
  // What the server's last answer said about recorded changes: a role change flips it.
  const changesIncluded = useRef<boolean | null>(null);
  // Tells a load of older items that the toggle switched the feed meanwhile.
  const currentFeedPath = useRef(feedPath);
  currentFeedPath.current = feedPath;

  // Takes the newest page, keeps the older pages already loaded and drops what is gone from
  // the newest page's range (deleted comments).
  const refresh = useCallback(async () => {
    const isNewest = beginRequest();
    const page = await api.get<ActivityPage>(feedPath);
    if (!isNewest()) return;
    const wasIncluded = changesIncluded.current;
    changesIncluded.current = page.changes_included;
    setHasOlder(page.has_more);
    setItems((current) => refreshedFeed(current, page, wasIncluded));
  }, [beginRequest, feedPath]);

  // `attempt` is a new function on every render, so the effects report failures themselves.
  const refreshOrShowError = useCallback(() => refresh().catch((e) => showError(errorMessage(e))), [refresh, showError]);

  useEffect(() => {
    setItems([]);
    changesIncluded.current = null;
    void refreshOrShowError();
  }, [refreshOrShowError]);

  // Changes made in other tabs, and the effects of our own, arrive as events for this card.
  useEffect(
    () =>
      subscribe((event) => {
        if (!event.card_id || event.card_id === card.id) void refreshOrShowError();
      }),
    [subscribe, card.id, refreshOrShowError],
  );

  const loadOlder = () =>
    attempt(async () => {
      setIsLoadingOlder(true);
      try {
        const oldest = items[items.length - 1];
        if (!oldest) return;
        // The time lets the server continue even when the oldest item was deleted meanwhile.
        const cursor = `before=${oldest.id}&before_at=${encodeURIComponent(oldest.created_at)}`;
        const page = await api.get<ActivityPage>(`${feedPath}${onlyComments ? "&" : "?"}${cursor}`);
        // Not for a feed that was switched, or whose view changed (role) while this was on its way.
        if (currentFeedPath.current !== feedPath || page.changes_included !== changesIncluded.current) return;
        setHasOlder(page.has_more);
        setItems((current) => olderFeed(current, page));
      } finally {
        setIsLoadingOlder(false);
      }
    });

  const add = () =>
    attempt(async () => {
      await api.post<Comment>(`/cards/${card.id}/comments`, { body: newBody.trim() });
      setCard((current) => ({ ...current, comment_count: current.comment_count + 1 }));
      setNewBody("");
      await refresh();
    });

  const saveEdit = (item: ActivityItem) =>
    attempt(async () => {
      const updated = await api.patch<Comment>(`/comments/${item.id}`, { body: editBody.trim() });
      setItems((current) => current.map((existing) => (existing.id === item.id ? { ...existing, body: updated.body, edited_at: updated.edited_at } : existing)));
      setEditingId(null);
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
              onKeyDown={onSubmitShortcut(() => {
                if (newBody.trim()) void add();
              })}
            />
            {newBody.trim() && (
              <div>
                <button className="button primary" title={withSubmitShortcut("Save")} onClick={() => void add()}>
                  Save
                </button>
              </div>
            )}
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
        const author = item.user_name ?? "Someone";
        const avatar = <Avatar name={author} color={item.avatar_color ?? ""} url={item.avatar_url} bot={item.bot} />;
        if (item.kind !== "comment") {
          return (
            <div key={item.id} className="activity-entry">
              {avatar}
              <div className="grow">
                <strong>{botLabel(author, item.bot)}</strong> {describeChange(item, view)}
                <div className="hint">{formatDateTime(item.created_at)}</div>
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
                <div className="stack">
                  <textarea
                    aria-label="Edit comment"
                    rows={3}
                    value={editBody}
                    autoFocus
                    onChange={(e) => setEditBody(e.target.value)}
                    onKeyDown={onSubmitShortcut(() => {
                      if (editBody.trim()) void saveEdit(item);
                    })}
                  />
                  <div className="row">
                    <button className="button primary" title={withSubmitShortcut("Save")} disabled={!editBody.trim()} onClick={() => void saveEdit(item)}>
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
                    <Markdown source={item.body ?? ""} />
                  </div>
                  {user?.id === item.user_id && canEdit && (
                    <div className="comment-actions">
                      <button
                        className="link-button"
                        onClick={() => {
                          setEditingId(item.id);
                          setEditBody(item.body ?? "");
                        }}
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
