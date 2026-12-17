import { useEffect, useRef, useState } from "react";
import { clientId } from "../api";
import { followBoard, followOverview, type OverviewTopic } from "../liveEvents";
import { throttleReload } from "./throttledReload";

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

/**
 * Calls reload when the lists of an overview page (the home page, the team boards page, the
 * cards page) may have changed: on a frame of the topic, after the stream was interrupted and
 * once when it first opens. Reloads are throttled and wait for a hidden page to be shown.
 * reload may change on every render (the cards page rebuilds it with its filters) without
 * reopening the stream.
 */
export function useOverviewReload(topic: OverviewTopic, reload: () => void) {
  const latestReload = useRef(reload);
  useEffect(() => {
    latestReload.current = reload;
  });

  useEffect(() => {
    const throttled = throttleReload(
      () => latestReload.current(),
      () => document.visibilityState === "hidden",
    );
    const stopFollowing = followOverview(topic, (frame) => {
      // A resync or a frame that is not "suspended" means the stream follows the boards again.
      if ("topic" in frame && frame.suspended) throttled.pollInstead();
      else throttled.stopPolling();
      throttled.request();
    });
    document.addEventListener("visibilitychange", throttled.pageShown);
    return () => {
      stopFollowing();
      document.removeEventListener("visibilitychange", throttled.pageShown);
      throttled.stop();
    };
  }, [topic]);
}
