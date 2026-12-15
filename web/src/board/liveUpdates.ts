import { useEffect, useRef, useState } from "react";
import { clientId } from "../api";

/** What the server sends (see "Live updates" in docs/design.md), ids only. */
export interface BoardEvent {
  type: string;
  card_id?: string;
  list_id?: string;
}

/** Not sent by the server: the stream was lost or ended, so events may have been missed. */
export const RESYNC: BoardEvent = { type: "resync" };

/**
 * Follows the board's event stream and hands every event caused by another tab to onEvent.
 * EventSource reconnects by itself; after a reconnect, or when the server refuses the stream
 * (access lost), onEvent gets RESYNC so the caller refetches. Returns whether the stream is up.
 */
export function useBoardEvents(boardId: string | undefined, onEvent: (event: BoardEvent) => void): boolean {
  const latestOnEvent = useRef(onEvent);
  useEffect(() => {
    latestOnEvent.current = onEvent;
  });
  const [isLive, setIsLive] = useState(true);

  useEffect(() => {
    if (!boardId) return;
    const source = new EventSource(`/api/boards/${boardId}/events`);
    let hasOpened = false;
    source.onopen = () => {
      setIsLive(true);
      if (hasOpened) latestOnEvent.current(RESYNC);
      hasOpened = true;
    };
    source.onerror = () => {
      setIsLive(false);
      // A refused stream is not retried by the browser; the refetch finds out why.
      if (source.readyState === EventSource.CLOSED) latestOnEvent.current(RESYNC);
    };
    source.onmessage = (message) => {
      const event = JSON.parse(message.data) as BoardEvent & { client_id?: string };
      if (event.client_id !== clientId) latestOnEvent.current(event);
    };
    return () => source.close();
  }, [boardId]);

  return isLive;
}
