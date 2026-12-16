import type { NotificationEntry } from "./types";

// The bell's panel and the notifications page show the same entries at the same time, so a read
// mark made in one is announced to the other with this window event (they do not talk otherwise).
const READ_EVENT = "lanes:notifications-read";

/** Which entries were marked read: these ids, all of them, or some the server marked ("changed", e.g. by reading a chat channel). */
type ReadMark = number[] | "all" | "changed";

export function announceRead(mark: ReadMark) {
  window.dispatchEvent(new CustomEvent<ReadMark>(READ_EVENT, { detail: mark }));
}

export function onRead(handler: (mark: ReadMark) => void): () => void {
  const listener = (event: Event) => handler((event as CustomEvent<ReadMark>).detail);
  window.addEventListener(READ_EVENT, listener);
  return () => window.removeEventListener(READ_EVENT, listener);
}

export function markedRead(entries: NotificationEntry[], mark: ReadMark): NotificationEntry[] {
  if (mark === "changed") return entries;
  return entries.map((entry) => (mark === "all" || mark.includes(entry.id) ? { ...entry, is_read: true } : entry));
}
