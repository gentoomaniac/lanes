import type { BoardEvent } from "./board/liveUpdates";
import type { ChatEvent } from "./chat/types";
import type { NotificationFrame } from "./notifications/types";
import { forgetSavedBoards } from "./offlineSaving.ts";
import { reportNetworkFailure } from "./online.ts";
import { retryDelayMs } from "./retryDelay.ts";

// The one event stream of this tab, GET /api/me/events (see "Live updates" in docs/design.md).
// Browsers allow six HTTP/1.1 connections per origin, so a tab holds at most one stream, and
// none while it sits in the back/forward cache or has been hidden for a while.

/** Not sent by the server: the stream was down, so events may have been missed. */
export const RESYNC = { type: "resync" };

/** What an overview topic frame says: the page's lists changed, refetch them. Nothing else is in a frame. */
export type OverviewTopic = "boards" | "cards";
export interface OverviewFrame {
  topic: OverviewTopic;
  /** The user knows too many boards to follow: the page reloads on a timer instead. */
  suspended?: boolean;
}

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
  /** The server refused the stream for this board; the stream goes on without it until the next retry. */
  isRefused: boolean;
}

interface OverviewFollower extends Follower<OverviewFrame | typeof RESYNC> {
  topic: OverviewTopic;
}

// A tab shows one board page and one chat at a time, and the notification bell and the notifications page together.
// It shows one overview page (home, team boards or cards) at a time as well.
let board: BoardFollower | null = null;
let chat: Follower<ChatEvent> | null = null;
let overview: OverviewFollower | null = null;
const notifications = new Set<Follower<NotificationFrame | typeof RESYNC>>();
let source: EventSource | null = null;
let isSuspended = false;
let isKeptOpenWhenHidden = false;
let isReopenQueued = false;
let hiddenTimer: ReturnType<typeof setTimeout> | undefined;
let retryTimer: ReturnType<typeof setTimeout> | undefined;
let failedAttempts = 0;

/** Sends the board's events, and RESYNC after interruptions, to onEvent until the returned function is called. */
export function followBoard(boardId: string, onEvent: (event: BoardEvent) => void, onLiveChange: (isLive: boolean) => void): () => void {
  const follower: BoardFollower = { boardId, onEvent, onLiveChange, hasOpened: false, isRefused: false };
  board = follower;
  stopRetrying();
  reopenSoon();
  return () => {
    if (board !== follower) return;
    board = null;
    stopRetrying();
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

/**
 * Sends the frames of an overview topic to onEvent until the returned function is called. Unlike
 * the other followers it also gets RESYNC on the first open: the page loaded before the stream
 * was there, so a change in between would be missed.
 */
export function followOverview(topic: OverviewTopic, onEvent: (event: OverviewFrame | typeof RESYNC) => void): () => void {
  const follower: OverviewFollower = { topic, onEvent, hasOpened: true };
  overview = follower;
  reopenSoon();
  return () => {
    if (overview !== follower) return;
    overview = null;
    reopenSoon();
  };
}

const observers = new Set<(frame: NotificationFrame) => void>();

/**
 * Sends every notification frame to `observer` until the returned function is called.
 * Unlike a follower it does not open the stream and gets no resyncs: it only listens in, so it
 * can sit next to the chat and the bell, which hold the stream.
 */
export function observeFrames(observer: (frame: NotificationFrame) => void): () => void {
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

/** Like followBoard, for the new notifications of the logged-in user; any number can follow. */
export function followNotifications(onEvent: (event: NotificationFrame | typeof RESYNC) => void): () => void {
  const follower: Follower<NotificationFrame | typeof RESYNC> = { onEvent, hasOpened: false };
  notifications.add(follower);
  reopenSoon();
  return () => {
    if (!notifications.delete(follower)) return;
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
  if (!followedBoard && !chat && !overview && notifications.size === 0) return;
  // A refused board is left out of the URL; the overview stays, it needs no board.
  const query = [
    followedBoard && `board=${encodeURIComponent(followedBoard.boardId)}`,
    overview && `overview=${overview.topic}`,
  ].filter(Boolean);
  const opened = new EventSource(query.length > 0 ? `/api/me/events?${query.join("&")}` : "/api/me/events");
  source = opened;

  // A follower that was there before this stream may have missed events while it was closed,
  // also on a mere board switch, so it resyncs (the chat reloads its channels then).
  opened.onopen = () => {
    for (const follower of [board, chat, overview, ...notifications]) {
      if (follower?.hasOpened) follower.onEvent(RESYNC);
      if (follower) follower.hasOpened = true;
    }
    // A board the server refused is not followed: the page must not claim to be live.
    board?.onLiveChange(followedBoard !== null);
    if (followedBoard || !board) failedAttempts = 0;
  };
  opened.onerror = () => {
    reportNetworkFailure();
    board?.onLiveChange(false);
    // The browser retries a broken stream by itself, but not one the server answered with an
    // error: the board is gone, the login ended or the server is down (nginx answers 502 while
    // it restarts). The followers refetch to find out which: a board that is really gone ends
    // its page, a login that ended reloads it. Meanwhile the chat goes on without the board
    // (and resyncs when that stream opens), and the stream is tried again with the board after
    // a growing pause.
    if (opened.readyState !== EventSource.CLOSED) return;
    chat?.onEvent(RESYNC);
    overview?.onEvent(RESYNC);
    notifications.forEach((follower) => follower.onEvent(RESYNC));
    if (followedBoard) followedBoard.isRefused = true;
    board?.onEvent(RESYNC);
    retryLater();
    if (followedBoard) reopen();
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
  });
  opened.addEventListener("overview", (message) => overview?.onEvent(JSON.parse(message.data)));
  opened.addEventListener("notification", (message) => {
    const frame: NotificationFrame = JSON.parse(message.data);
    notifications.forEach((follower) => follower.onEvent(frame));
    observers.forEach((observer) => observer(frame));
  });
}

// Nothing else would try a closed stream again. The board is part of the retry, since a passing
// server error is the likeliest reason it was refused; the growing pause keeps a board that is
// really gone from looping until its page, told to resync, leaves it and stopRetrying ends it.
function retryLater() {
  clearTimeout(retryTimer);
  retryTimer = setTimeout(() => {
    if (board) board.isRefused = false;
    reopen();
  }, retryDelayMs(failedAttempts++));
}

function stopRetrying() {
  clearTimeout(retryTimer);
  failedAttempts = 0;
}

function suspend() {
  isSuspended = true;
  stopRetrying();
  source?.close();
  source = null;
  board?.onLiveChange(false);
}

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
