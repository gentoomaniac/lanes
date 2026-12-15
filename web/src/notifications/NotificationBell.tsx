import { useCallback, useEffect, useState } from "react";
import { useNavigate } from "react-router";
import { api, errorMessage } from "../api";
import { formatAgo } from "../chat/time";
import { Avatar } from "../components/Avatar";
import { Icon } from "../components/Icon";
import { Popover } from "../components/Popover";
import { followNotifications } from "../liveEvents";
import { describe, entryPath } from "./describe";
import type { NotificationEntry, NotificationPage } from "./types";
import "./notifications.css";

/** Sent to the chat to open a channel; see ChatProvider. */
export const OPEN_CHAT_EVENT = "lanes:open-chat";

const MAX_BADGE = 99;

function listPath(onlyUnread: boolean, before?: number): string {
  return `/notifications?${onlyUnread ? "unread=1&" : ""}${before ? `before=${before}` : ""}`;
}

function EmptyState({ isFiltered }: { isFiltered: boolean }) {
  return (
    <div className="notification-empty">
      <svg viewBox="0 0 96 96" width="96" height="96" fill="none" stroke="currentColor" strokeWidth="3" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
        <circle className="notification-empty-disc" cx="48" cy="48" r="40" stroke="none" />
        <path d="M32 58V44a16 16 0 0 1 32 0v14l5 5H27zM42 69a6 6 0 0 0 12 0" />
        <path d="M42 42l5 5 8-9" />
      </svg>
      <p>{isFiltered ? "You're all caught up." : "Nothing yet."}</p>
      <p className="hint">{isFiltered ? "New notifications show up here as they happen." : "Watch cards and boards to hear about changes to them."}</p>
    </div>
  );
}

function Entry({ entry, onOpen, onMarkRead }: { entry: NotificationEntry; onOpen: () => void; onMarkRead: () => void }) {
  const { action, subject, suffix } = describe(entry);
  return (
    <li className={`notification-entry ${entry.is_read ? "" : "unread"}`}>
      <button className="notification-main" onClick={onOpen}>
        {entry.actor ? (
          <Avatar name={entry.actor.name} color={entry.actor.avatar_color} />
        ) : (
          <span className="avatar avatar-md notification-system">
            <Icon name="clock" size={16} />
          </span>
        )}
        <span className="notification-text">
          <span>
            {entry.actor && <strong>{entry.actor.name} </strong>}
            {action && `${action} `}
            <strong>{subject}</strong>
            {suffix && ` ${suffix}`}
          </span>
          <span className="hint">
            {[entry.card && entry.board?.title, formatAgo(entry.created_at)].filter(Boolean).join(" · ")}
          </span>
        </span>
      </button>
      {!entry.is_read && (
        <button className="icon-button" aria-label="Mark as read" title="Mark as read" onClick={onMarkRead}>
          <Icon name="check" size={16} />
        </button>
      )}
    </li>
  );
}

/**
 * The bell of the top bar with its unread badge, and the panel it opens. The count and the
 * open panel follow the tab's one event stream (see liveEvents.ts).
 */
export function NotificationBell({ onOpenSettings }: { onOpenSettings: () => void }) {
  const navigate = useNavigate();
  const [unread, setUnread] = useState(0);
  const [isOpen, setIsOpen] = useState(false);
  const [isMenuOpen, setIsMenuOpen] = useState(false);
  const [onlyUnread, setOnlyUnread] = useState(true);
  const [entries, setEntries] = useState<NotificationEntry[] | null>(null);
  const [hasMore, setHasMore] = useState(false);
  const [error, setError] = useState("");
  // Counts the interruptions of the stream, so that an open panel reloads after each.
  const [resyncs, setResyncs] = useState(0);

  const loadUnread = useCallback(() => {
    api.get<{ unread: number }>("/notifications/unread-count").then((count) => setUnread(count.unread), () => {});
  }, []);

  useEffect(() => {
    loadUnread();
    return followNotifications((event) => {
      if (!("unread" in event)) {
        loadUnread();
        setResyncs((count) => count + 1);
        return;
      }
      setUnread(event.unread);
      setEntries((current) => current && (current.some((entry) => entry.id === event.notification.id) ? current : [event.notification, ...current]));
    });
  }, [loadUnread]);

  useEffect(() => {
    if (!isOpen) return;
    setError("");
    api.get<NotificationPage>(listPath(onlyUnread)).then(
      (page) => {
        setEntries(page.notifications);
        setHasMore(page.has_more);
      },
      (e) => setError(errorMessage(e)),
    );
  }, [isOpen, onlyUnread, resyncs]);

  const loadMore = async () => {
    if (!entries?.length) return;
    try {
      const page = await api.get<NotificationPage>(listPath(onlyUnread, entries[entries.length - 1].id));
      setEntries((current) => [...(current ?? []), ...page.notifications]);
      setHasMore(page.has_more);
    } catch (e) {
      setError(errorMessage(e));
    }
  };

  const markRead = (entry: NotificationEntry) => {
    if (entry.is_read) return;
    setEntries((current) => current && current.map((other) => (other.id === entry.id ? { ...other, is_read: true } : other)));
    setUnread((count) => Math.max(0, count - 1));
    api.post(`/notifications/${entry.id}/read`).catch(() => loadUnread());
  };

  const markAllRead = () => {
    setIsMenuOpen(false);
    setEntries((current) => current && current.map((entry) => ({ ...entry, is_read: true })));
    setUnread(0);
    api.post("/notifications/read-all").catch(() => loadUnread());
  };

  const open = (entry: NotificationEntry, close: () => void) => {
    markRead(entry);
    close();
    const path = entryPath(entry);
    if (path) navigate(path);
    else window.dispatchEvent(new CustomEvent(OPEN_CHAT_EVENT, { detail: entry.channel_id }));
  };

  const badge = unread > 0 && <span className="bell-badge">{unread > MAX_BADGE ? `${MAX_BADGE}+` : unread}</span>;
  return (
    <Popover
      button={
        <>
          <Icon name="bell" size={18} />
          {badge}
        </>
      }
      buttonClassName="icon-button bell-button"
      buttonTitle={unread > 0 ? `${unread} unread notifications` : "Notifications"}
      title="Notifications"
      align="right"
      isOpen={isOpen}
      onOpenChange={(value) => {
        setIsOpen(value);
        setIsMenuOpen(false);
      }}
    >
      {(close) => (
        <div className="notification-panel">
          <div className="notification-header">
            <label className="notification-toggle">
              <input type="checkbox" checked={onlyUnread} onChange={(event) => setOnlyUnread(event.target.checked)} /> Only show unread
            </label>
            <button className="icon-button" aria-label="Notification actions" aria-expanded={isMenuOpen} onClick={() => setIsMenuOpen(!isMenuOpen)}>
              <Icon name="more" size={16} />
            </button>
            {isMenuOpen && (
              <div className="menu notification-menu">
                <button className="menu-item" onClick={markAllRead}>
                  <Icon name="check" /> Mark all as read
                </button>
                <button
                  className="menu-item"
                  onClick={() => {
                    close();
                    onOpenSettings();
                  }}
                >
                  Notification settings
                </button>
              </div>
            )}
          </div>
          {error && <p className="form-error">{error}</p>}
          {entries?.length === 0 && <EmptyState isFiltered={onlyUnread} />}
          {entries && entries.length > 0 && (
            <ul className="notification-list">
              {entries.map((entry) => (
                <Entry key={entry.id} entry={entry} onOpen={() => open(entry, close)} onMarkRead={() => markRead(entry)} />
              ))}
            </ul>
          )}
          {hasMore && (
            <button className="button wide" onClick={() => void loadMore()}>
              Load more
            </button>
          )}
        </div>
      )}
    </Popover>
  );
}
