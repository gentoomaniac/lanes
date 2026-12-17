import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { api, errorMessage } from "../api";
import { newestRequestGuard } from "../newestRequest";
import { withNewestPage, withOlderPage, type BackwardPages } from "../olderKept";
import { keepChanged } from "./keepChanged";
import type { ChatMessage, MessagePage } from "./types";
import { withArrived, withReplaced } from "./withArrived";

/**
 * The messages of a channel or the replies of a thread, newest at the end, as read from `path`
 * (an endpoint answering with a MessagePage). Fetching again keeps the older pages the user
 * loaded, except after a resync: events were missed then, so older pages may hold messages that
 * were edited or deleted meanwhile, and only the newest page is taken. `messages` is null until
 * the first page is there.
 *
 * `watchMessages` notes the moment a fetch of the page begins and returns a function telling
 * whether a message was fetched on its own since: such a message stays as it is when the page
 * arrives, because its data is newer than the page's. A message added with `append` while a page
 * is fetched (also before the first one is there) follows that page, which cannot hold it.
 */
export function useMessageHistory(path: string, watchMessages?: () => (id: string) => boolean) {
  const [history, setHistory] = useState<BackwardPages<ChatMessage> | null>(null);
  const [error, setError] = useState("");
  // Tells a load of older messages that the path switched meanwhile.
  const currentPath = useRef(path);
  currentPath.current = path;
  // Events can make several fetches overlap, and the path can change while one is on its way;
  // only the newest request may apply its answer.
  const beginRequest = useMemo(newestRequestGuard, []);

  // Messages appended while a fetch is in flight; each fetch takes those that came after it began.
  // Nothing is kept while no fetch is in flight, which is what keeps the indexes fetches take
  // into the array valid.
  const arrivals = useRef<ChatMessage[]>([]);
  // The messages fetched on their own and put in with `replace` in the same window.
  const replacements = useRef<ChatMessage[]>([]);
  const fetchesInFlight = useRef(0);

  const watchMessagesRef = useRef(watchMessages);
  watchMessagesRef.current = watchMessages;

  const refresh = useCallback(async (isResync = false) => {
    const isNewest = beginRequest();
    const isMessageChanged = watchMessagesRef.current?.() ?? (() => false);
    const arrivalsBefore = arrivals.current.length;
    const replacementsBefore = replacements.current.length;
    fetchesInFlight.current++;
    try {
      const page = await api.get<MessagePage>(path);
      if (!isNewest()) return;
      setError("");
      const arrived = arrivals.current.slice(arrivalsBefore);
      const replaced = replacements.current.slice(replacementsBefore);
      setHistory((current) => {
        const kept = keepChanged(page.messages, current?.items ?? [], isMessageChanged);
        // Only a message fetched after the page began is newer than it (also while there is no list to keep it from).
        const items = withReplaced(withArrived(kept, current?.items ?? [], arrived), replaced.filter((message) => isMessageChanged(message.id)));
        const newest = { items, hasOlder: page.has_more };
        return isResync ? newest : withNewestPage(current, newest);
      });
    } catch (problem) {
      if (isNewest()) setError(errorMessage(problem));
    } finally {
      if (--fetchesInFlight.current === 0) {
        arrivals.current = [];
        replacements.current = [];
      }
    }
  }, [path, beginRequest]);

  useEffect(() => {
    setHistory(null);
    setError("");
    void refresh();
  }, [refresh]);

  const loadOlder = async () => {
    const oldest = history?.items[0];
    if (!oldest) return;
    const page = await api.get<MessagePage>(`${path}?before=${oldest.id}`);
    if (currentPath.current !== path) return;
    setHistory((current) => withOlderPage(current, { items: page.messages, hasOlder: page.has_more }));
  };

  /** Changes the loaded messages, e.g. with the answer or the event of a single message. */
  const update = (change: (messages: ChatMessage[]) => ChatMessage[]) =>
    setHistory((current) => current && { ...current, items: change(current.items) });

  /** Puts in a message that was fetched on its own, where the list has it. */
  const replace = (message: ChatMessage) => {
    if (fetchesInFlight.current > 0) replacements.current.push(message);
    update((current) => withReplaced(current, [message]));
  };

  /** Adds a new message at the end, or replaces it if the list has it already. */
  const append = (message: ChatMessage) => {
    if (fetchesInFlight.current > 0) arrivals.current.push(message);
    update((current) => (current.some((existing) => existing.id === message.id) ? withReplaced(current, [message]) : [...current, message]));
  };

  return { messages: history?.items ?? null, hasMore: history?.hasOlder ?? false, error, refresh, loadOlder, update, replace, append, markRequest: beginRequest.mark };
}
