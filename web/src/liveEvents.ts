import type { BoardEvent } from "./board/liveUpdates";
import type { ChatEvent } from "./chat/types";
import type { NotificationFrame } from "./notifications/types";
import { forgetSavedBoards } from "./offlineSaving";
import { reportNetworkFailure } from "./online";

// The one event stream of this tab, GET /api/me/events (see "Live updates" in docs/design.md).
// Browsers allow six HTTP/1.1 connections per origin, so a tab holds at most one stream, and
// none while it sits in the back/forward cache or has been hidden for a while.

/** Not sent by the server: the stream was down, so events may have been missed. */
export const RESYNC = { type: "resync" };

/** A hidden tab gives its connection back after this long and resyncs when it is shown again. */
const HIDDEN_CLOSE_MS = 5 * 60 * 1000;

interface Follower<Event> {
  onEvent: (event: Event) => void;
  /** Whether the stream has opened since this follower came, so that later opens are resyncs. */
  hasOpened: boolean;
}

interface BoardFollower extends Follower<BoardEvent> {
  boardId: string;
  onLiveChange: (isLive: boolean) => void;
  /** The server refused the stream for this board; the stream goes on without it. */
  isRefused: boolean;
}

// A tab shows one board page, one chat and one notification bell at a time.
let board: BoardFollower | null = null;
let chat: Follower<ChatEvent> | null = null;
let notifications: Follower<NotificationFrame | typeof RESYNC> | null = null;
let source: EventSource | null = null;
let isSuspended = false;
let isKeptOpenWhenHidden = false;
let isReopenQueued = false;
let hiddenTimer: ReturnType<typeof setTimeout> | undefined;

/** Sends the board's events, and RESYNC after interruptions, to onEvent until the returned function is called. */
export function followBoard(boardId: string, onEvent: (event: BoardEvent) => void, onLiveChange: (isLive: boolean) => void): () => void {
  const follower: BoardFollower = { boardId, onEvent, onLiveChange, hasOpened: false, isRefused: false };
  board = follower;
  reopenSoon();
  return () => {
    if (board !== follower) return;
    board = null;
    reopenSoon();
  };
}

/** Like followBoard, for the chat events of the logged-in user. */
export function followChat(onEvent: (event: ChatEvent) => void): () => void {
  const follower: Follower<ChatEvent> = { onEvent, hasOpened: false };
  chat = follower;
  reopenSoon();
  return () => {
    if (chat !== follower) return;
    chat = null;
    reopenSoon();
  };
}

/** A frame of the stream as the desktop notifications see it, next to the follower of the same kind. */
export type ObservedFrame = { kind: "notification"; frame: NotificationFrame } | { kind: "chat"; event: ChatEvent };

const observers = new Set<(frame: ObservedFrame) => void>();

/**
 * Sends every notification and chat frame to `observer` until the returned function is called.
 * Unlike a follower it does not open the stream and gets no resyncs: it only listens in, so it
 * can sit next to the chat and the bell, which hold the stream.
 */
export function observeFrames(observer: (frame: ObservedFrame) => void): () => void {
  observers.add(observer);
  return () => void observers.delete(observer);
}

/**
 * The tab that shows the desktop notifications keeps its stream while hidden, since a hidden
 * tab is exactly when they are wanted; every other hidden tab still gives its connection back.
 */
export function keepOpenWhenHidden(isKept: boolean) {
  isKeptOpenWhenHidden = isKept;
  clearTimeout(hiddenTimer);
  if (isKept) resume();
  else if (document.visibilityState === "hidden") hiddenTimer = setTimeout(suspend, HIDDEN_CLOSE_MS);
}

/** Like followBoard, for the new notifications of the logged-in user. */
export function followNotifications(onEvent: (event: NotificationFrame | typeof RESYNC) => void): () => void {
  const follower: Follower<NotificationFrame | typeof RESYNC> = { onEvent, hasOpened: false };
  notifications = follower;
  reopenSoon();
  return () => {
    if (notifications !== follower) return;
    notifications = null;
    reopenSoon();
  };
}

// React runs the cleanup of one effect and the setup of the next back to back (a board
// switch, a login); one reopen after both serves them.
function reopenSoon() {
  if (isReopenQueued) return;
  isReopenQueued = true;
  queueMicrotask(() => {
    isReopenQueued = false;
    reopen();
  });
}

function reopen() {
  source?.close();
  source = null;
  if (isSuspended) return;
  const followedBoard = board?.isRefused ? null : board;
  if (!followedBoard && !chat && !notifications) return;
  const opened = new EventSource(followedBoard ? `/api/me/events?board=${encodeURIComponent(followedBoard.boardId)}` : "/api/me/events");
  source = opened;

  // A follower that was there before this stream may have missed events while it was closed,
  // also on a mere board switch, so it resyncs (the chat reloads its channels then).
  opened.onopen = () => {
    for (const follower of [board, chat, notifications]) {
      if (follower?.hasOpened) follower.onEvent(RESYNC);
      if (follower) follower.hasOpened = true;
    }
    board?.onLiveChange(true);
  };
  opened.onerror = () => {
    reportNetworkFailure();
    board?.onLiveChange(false);
    // The browser retries a broken stream by itself, but not one the server refused: the board
    // is gone, the login ended or the server is down. The followers refetch to find out which;
    // the chat goes on without the board (and resyncs when that stream opens).
    if (opened.readyState !== EventSource.CLOSED) return;
    if (followedBoard) {
      followedBoard.isRefused = true;
      followedBoard.onEvent(RESYNC);
      reopen();
    } else {
      chat?.onEvent(RESYNC);
      notifications?.onEvent(RESYNC);
    }
  };
  opened.addEventListener("board", (message) => board?.onEvent(JSON.parse(message.data)));
  // Access to the board ended: its saved copy goes, and the page refetches to find out and close it.
  opened.addEventListener("access", (message) => {
    const { board_id: boardId }: { board_id: string } = JSON.parse(message.data);
    void forgetSavedBoards([boardId]);
    if (board?.boardId === boardId) board.onEvent(RESYNC);
  });
  opened.addEventListener("chat", (message) => {
    const event: ChatEvent = JSON.parse(message.data);
    chat?.onEvent(event);
    observers.forEach((observer) => observer({ kind: "chat", event }));
  });
  opened.addEventListener("notification", (message) => {
    const frame: NotificationFrame = JSON.parse(message.data);
    notifications?.onEvent(frame);
    observers.forEach((observer) => observer({ kind: "notification", frame }));
  });
}

function suspend() {
  isSuspended = true;
  source?.close();
  source = null;
  board?.onLiveChange(false);
}

// Coming back is also the moment to try a refused board again: it may have been a passing
// server error. Retrying it at once, whenever the chat stream opens, would loop on a board that
// is really gone.
function resume() {
  if (!isSuspended) return;
  isSuspended = false;
  if (board) board.isRefused = false;
  reopen();
}

// A page in the back/forward cache must not keep its stream open; restored, it resyncs.
window.addEventListener("pagehide", suspend);
window.addEventListener("pageshow", resume);
document.addEventListener("visibilitychange", () => {
  clearTimeout(hiddenTimer);
  if (document.visibilityState !== "hidden") resume();
  else if (!isKeptOpenWhenHidden) hiddenTimer = setTimeout(suspend, HIDDEN_CLOSE_MS);
});
