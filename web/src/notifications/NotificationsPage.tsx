import { useCallback, useEffect, useRef, useState } from "react";
import { Link, useNavigate } from "react-router";
import { api, errorMessage } from "../api";
import { formatDay, isSameDay } from "../chat/time";
import { FormError } from "../components/FormError";
import { followNotifications } from "../liveEvents";
import { newestRequestGuard } from "../newestRequest";
import { PREFERENCES_PATH } from "../pages/settings/sections";
import { OnlineOnly } from "../pages/settings/OnlineOnly";
import { entryPath } from "./describe";
import { OPEN_CHAT_EVENT } from "./NotificationBell";
import { NotificationEntryRow } from "./NotificationEntryRow";
import { withLiveEntries } from "./liveEntries";
import { announceRead, markedRead, onRead } from "./readMarks";
import type { NotificationEntry, NotificationPage } from "./types";
import "./notifications.css";

type Group = NotificationEntry["reason"] | "";

/** The kinds the page filters by: the reasons of the API. */
const GROUPS: { reason: Group; label: string }[] = [
  { reason: "", label: "All" },
  { reason: "mention", label: "Mentions" },
  { reason: "added", label: "Assigned and added" },
  { reason: "due", label: "Due dates" },
  { reason: "watching", label: "Watched cards" },
  { reason: "chat", label: "Chat" },
];

function listPath(group: Group, onlyUnread: boolean, before?: number): string {
  const query = new URLSearchParams({ limit: "30" });
  if (group) query.set("reason", group);
  if (onlyUnread) query.set("unread", "1");
  if (before) query.set("before", String(before));
  return `/notifications?${query}`;
}

/** Entries in runs of one day each, in the order they come. */
function byDay(entries: NotificationEntry[]): { day: string; entries: NotificationEntry[] }[] {
  const days: { day: string; entries: NotificationEntry[] }[] = [];
  for (const entry of entries) {
    const last = days[days.length - 1];
    if (last && isSameDay(last.entries[0].created_at, entry.created_at)) last.entries.push(entry);
    else days.push({ day: formatDay(entry.created_at), entries: [entry] });
  }
  return days;
}

function Notifications() {
  const navigate = useNavigate();
  const [group, setGroup] = useState<Group>("");
  const [onlyUnread, setOnlyUnread] = useState(false);
  const [entries, setEntries] = useState<NotificationEntry[] | null>(null);
  const [hasMore, setHasMore] = useState(false);
  const [isLoadingMore, setIsLoadingMore] = useState(false);
  const [error, setError] = useState("");
  // Counts the interruptions of the stream, so that the list reloads after each.
  const [resyncs, setResyncs] = useState(0);
  const newestLoad = useRef(newestRequestGuard()).current;
  // The listeners and answers below outlive renders, so they read the filters from here.
  const shown = useRef({ group, onlyUnread });
  shown.current = { group, onlyUnread };
  const matchesFilters = (entry: NotificationEntry) => (!shown.current.group || entry.reason === shown.current.group) && (!shown.current.onlyUnread || !entry.is_read);
  // Tells whether the newest load started so far is the one asked about; "Load more" asks it too.
  const isLatestLoad = useRef<() => boolean>(() => true);

  useEffect(() => {
    const isCurrent = newestLoad();
    isLatestLoad.current = isCurrent;
    setError("");
    api.get<NotificationPage>(listPath(group, onlyUnread)).then(
      (page) => {
        if (!isCurrent()) return;
        setEntries((current) => withLiveEntries(page.notifications, current, matchesFilters));
        setHasMore(page.has_more);
      },
      (e) => isCurrent() && setError(errorMessage(e)),
    );
  }, [group, onlyUnread, resyncs, newestLoad]);

  // New notifications arrive on top, if the filter lets them in. The follower stays for the life
  // of the page: following again would reopen the stream and could miss a notification meanwhile.
  useEffect(
    () =>
      followNotifications((event) => {
        if (!("unread" in event)) {
          setResyncs((count) => count + 1);
          return;
        }
        const entry = event.notification;
        if (!matchesFilters(entry)) return;
        setEntries((current) => (current?.some((other) => other.id === entry.id) ? current : [entry, ...(current ?? [])]));
      }),
    [],
  );
  // Read marks made in the bell.
  useEffect(
    () =>
      onRead((mark) => {
        if (mark === "changed") setResyncs((count) => count + 1);
        else setEntries((current) => current && markedRead(current, mark));
      }),
    [],
  );

  const loadMore = async () => {
    const oldest = entries?.[entries.length - 1];
    if (!oldest) return;
    const isCurrent = isLatestLoad.current;
    setIsLoadingMore(true);
    try {
      const page = await api.get<NotificationPage>(listPath(group, onlyUnread, oldest.id));
      if (!isCurrent()) return;
      setEntries((current) => [...(current ?? []), ...page.notifications]);
      setHasMore(page.has_more);
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setIsLoadingMore(false);
    }
  };

  const markRead = useCallback((entry: NotificationEntry) => {
    if (entry.is_read) return;
    setEntries((current) => current && markedRead(current, [entry.id]));
    api.post(`/notifications/${entry.id}/read`).then(
      () => announceRead([entry.id]),
      (e) => setError(errorMessage(e)),
    );
  }, []);

  const markAllRead = () => {
    api.post("/notifications/read-all").then(
      () => announceRead("all"),
      (e) => setError(errorMessage(e)),
    );
  };

  const open = (entry: NotificationEntry) => {
    markRead(entry);
    const path = entryPath(entry);
    if (path) navigate(path);
    else window.dispatchEvent(new CustomEvent(OPEN_CHAT_EVENT, { detail: entry.channel_id }));
  };

  return (
    <>
      <div className="notifications-filters">
        {GROUPS.map((candidate) => (
          <button key={candidate.reason} className={`button ${group === candidate.reason ? "primary" : ""}`} aria-pressed={group === candidate.reason} onClick={() => setGroup(candidate.reason)}>
            {candidate.label}
          </button>
        ))}
      </div>
      <div className="notifications-toolbar">
        <label className="picker-row">
          <input type="checkbox" checked={onlyUnread} onChange={(event) => setOnlyUnread(event.target.checked)} /> Only show unread
        </label>
        <button className="button" onClick={markAllRead}>
          Mark all as read
        </button>
      </div>
      <FormError message={error} />
      {entries === null && !error && <p className="hint">Loading…</p>}
      {entries?.length === 0 && (
        <p className="hint">{onlyUnread ? "Nothing unread here." : "Nothing here yet."} Notifications are kept for 90 days.</p>
      )}
      {byDay(entries ?? []).map(({ day, entries: dayEntries }) => (
        <section key={day} className="notifications-day">
          <h2>{day}</h2>
          <ul className="notification-list">
            {dayEntries.map((entry) => (
              <NotificationEntryRow key={entry.id} entry={entry} onOpen={() => open(entry)} onMarkRead={() => markRead(entry)} />
            ))}
          </ul>
        </section>
      ))}
      {hasMore && (
        <button className="button" disabled={isLoadingMore} onClick={() => void loadMore()}>
          Load more
        </button>
      )}
      {entries && entries.length > 0 && !hasMore && <p className="hint">That is everything from the last 90 days; older notifications are deleted.</p>}
    </>
  );
}

/** Everything that concerns the user, newest first: what the bell shows and what desktop notifications announce. */
export function NotificationsPage() {
  return (
    <div className="stack notifications-page">
      <h1>Notifications</h1>
      <p className="hint">
        Mentions, cards and boards you are added to, due dates, changes to what you watch and, if you turned them on, every chat message. Choose what also appears as a desktop notification in your{" "}
        <Link to={PREFERENCES_PATH}>settings</Link>.
      </p>
      <OnlineOnly what="Your notifications">
        <Notifications />
      </OnlineOnly>
    </div>
  );
}
