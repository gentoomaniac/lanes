import { useCallback, useEffect, useRef, useState } from "react";
import { Link, useNavigate } from "react-router";
import { api, errorMessage } from "../api";
import { FormError } from "../components/FormError";
import { Icon } from "../components/Icon";
import { Popover } from "../components/Popover";
import { followNotifications } from "../liveEvents";
import { NOTIFICATIONS_PATH } from "../pages/settings/sections";
import { entryPath } from "./describe";
import { NotificationEntryRow } from "./NotificationEntryRow";
import { announceRead, markedRead, onRead } from "./readMarks";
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
  // Counts the reads of the list from its start, so that a "Load more" answer of an older list can be told and dropped.
  const listReads = useRef(0);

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

  // Read marks made on the notifications page.
  useEffect(
    () =>
      onRead((mark) => {
        setEntries((current) => current && markedRead(current, mark));
        if (mark === "changed") setResyncs((count) => count + 1);
        loadUnread();
      }),
    [loadUnread],
  );

  useEffect(() => {
    if (!isOpen) return;
    setError("");
    listReads.current++;
    // A filter toggled while the list loads starts a second read; the answer of the first must not replace the second's.
    let isStale = false;
    api.get<NotificationPage>(listPath(onlyUnread)).then(
      (page) => {
        if (isStale) return;
        setEntries(page.notifications);
        setHasMore(page.has_more);
      },
      (e) => {
        if (!isStale) setError(errorMessage(e));
      },
    );
    return () => {
      isStale = true;
    };
  }, [isOpen, onlyUnread, resyncs]);

  const loadMore = async () => {
    if (!entries?.length) return;
    const read = listReads.current;
    try {
      const page = await api.get<NotificationPage>(listPath(onlyUnread, entries[entries.length - 1].id));
      if (read !== listReads.current) return;
      setEntries((current) => [...(current ?? []), ...page.notifications]);
      setHasMore(page.has_more);
    } catch (e) {
      if (read === listReads.current) setError(errorMessage(e));
    }
  };

  const markRead = (entry: NotificationEntry) => {
    if (entry.is_read) return;
    setEntries((current) => current && markedRead(current, [entry.id]));
    setUnread((count) => Math.max(0, count - 1));
    api.post(`/notifications/${entry.id}/read`).then(() => announceRead([entry.id]), () => loadUnread());
  };

  const markAllRead = () => {
    setIsMenuOpen(false);
    setEntries((current) => current && markedRead(current, "all"));
    setUnread(0);
    api.post("/notifications/read-all").then(() => announceRead("all"), () => loadUnread());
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
            <label className="picker-row">
              <input type="checkbox" checked={onlyUnread} onChange={(event) => setOnlyUnread(event.target.checked)} /> Only show unread
            </label>
            <button className="icon-button" aria-label="Notification actions" aria-expanded={isMenuOpen} onClick={() => setIsMenuOpen(!isMenuOpen)}>
              <Icon name="more" size={16} />
            </button>
          </div>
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
          <FormError message={error} />
          {entries?.length === 0 && <EmptyState isFiltered={onlyUnread} />}
          {entries && entries.length > 0 && (
            <ul className="notification-list">
              {entries.map((entry) => (
                <NotificationEntryRow key={entry.id} entry={entry} onOpen={() => open(entry, close)} onMarkRead={() => markRead(entry)} />
              ))}
            </ul>
          )}
          {hasMore && (
            <button className="button wide" onClick={() => void loadMore()}>
              Load more
            </button>
          )}
          <Link className="button wide" to={NOTIFICATIONS_PATH} onClick={close}>
            View all
          </Link>
        </div>
      )}
    </Popover>
  );
}
