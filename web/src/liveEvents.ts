import type { BoardEvent } from "./board/liveUpdates";
import type { ChatEvent } from "./chat/types";

// The one event stream of this tab, GET /api/me/events (see "Live updates" in docs/design.md).
// Browsers allow six HTTP/1.1 connections per origin, so a tab holds at most one stream.

/** Not sent by the server: the stream was down, so events may have been missed. */
export const RESYNC = { type: "resync" };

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

// A tab shows one board page and one chat at a time.
let board: BoardFollower | null = null;
let chat: Follower<ChatEvent> | null = null;
let source: EventSource | null = null;
let isReopenQueued = false;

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
  const followedBoard = board?.isRefused ? null : board;
  if (!followedBoard && !chat) return;
  const opened = new EventSource(followedBoard ? `/api/me/events?board=${encodeURIComponent(followedBoard.boardId)}` : "/api/me/events");
  source = opened;

  // A follower that was there before this stream may have missed events while it was closed,
  // also on a mere board switch, so it resyncs (the chat reloads its channels then).
  opened.onopen = () => {
    for (const follower of [board, chat]) {
      if (follower?.hasOpened) follower.onEvent(RESYNC);
      if (follower) follower.hasOpened = true;
    }
    board?.onLiveChange(true);
  };
  opened.onerror = () => {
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
    }
  };
  opened.addEventListener("board", (message) => board?.onEvent(JSON.parse(message.data)));
  opened.addEventListener("chat", (message) => chat?.onEvent(JSON.parse(message.data)));
}
