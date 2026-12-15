import { useEffect, useRef, useState } from "react";
import { clientId } from "../api";
import { followBoard } from "../liveEvents";

/** What the server sends (see "Live updates" in docs/design.md), ids only. */
export interface BoardEvent {
  type: string;
  card_id?: string;
  list_id?: string;
}

/**
 * Follows the board's events on the tab's stream and hands every event caused by another tab
 * to onEvent. After the stream was interrupted, or when the server refuses it (access lost),
 * onEvent gets RESYNC so the caller refetches. Returns whether the stream is up.
 */
export function useBoardEvents(boardId: string | undefined, onEvent: (event: BoardEvent) => void): boolean {
  const latestOnEvent = useRef(onEvent);
  useEffect(() => {
    latestOnEvent.current = onEvent;
  });
  const [isLive, setIsLive] = useState(true);

  useEffect(() => {
    if (!boardId) return;
    return followBoard(
      boardId,
      (event: BoardEvent & { client_id?: string }) => {
        if (event.client_id !== clientId) latestOnEvent.current(event);
      },
      setIsLive,
    );
  }, [boardId]);

  return isLive;
}
