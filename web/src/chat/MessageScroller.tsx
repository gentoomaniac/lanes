import { Fragment, useLayoutEffect, useRef, type ReactNode } from "react";
import { formatDay, isSameDay } from "./time";
import type { ChatMessage } from "./types";

/** How close to an edge counts as "at" the edge, in pixels. */
const EDGE_PX = 60;

interface MessageScrollerProps {
  /** Oldest first. */
  messages: ChatMessage[];
  renderMessage: (message: ChatMessage) => ReactNode;
  /** Older messages exist; onLoadOlder is called when the user scrolls to the top. */
  hasMore?: boolean;
  onLoadOlder?: () => Promise<void>;
  /** Shown above the messages. */
  header?: ReactNode;
}

/**
 * A scrolling message list with day separators. It stays at the bottom while new messages
 * arrive (unless the user scrolled up), and keeps what the user looks at in place when older
 * messages are added above.
 */
export function MessageScroller({ messages, renderMessage, hasMore, onLoadOlder, header }: MessageScrollerProps) {
  const scrollerRef = useRef<HTMLDivElement>(null);
  const isAtBottom = useRef(true);
  const isLoadingOlder = useRef(false);
  const beforeLoading = useRef<{ height: number; firstId: string | undefined } | null>(null);
  const firstId = messages[0]?.id;
  const lastId = messages[messages.length - 1]?.id;

  useLayoutEffect(() => {
    const scroller = scrollerRef.current!;
    if (beforeLoading.current && beforeLoading.current.firstId !== firstId) {
      scroller.scrollTop += scroller.scrollHeight - beforeLoading.current.height;
      beforeLoading.current = null;
    } else if (isAtBottom.current) {
      scroller.scrollTop = scroller.scrollHeight;
    }
  }, [firstId, lastId]);

  const onScroll = () => {
    const scroller = scrollerRef.current!;
    isAtBottom.current = scroller.scrollHeight - scroller.scrollTop - scroller.clientHeight < EDGE_PX;
    if (scroller.scrollTop < EDGE_PX && hasMore && onLoadOlder && !isLoadingOlder.current) {
      isLoadingOlder.current = true;
      beforeLoading.current = { height: scroller.scrollHeight, firstId };
      onLoadOlder().finally(() => {
        isLoadingOlder.current = false;
      });
    }
  };

  return (
    <div className="chat-scroller" ref={scrollerRef} onScroll={onScroll}>
      {header}
      {messages.map((message, index) => (
        <Fragment key={message.id}>
          {(index === 0 || !isSameDay(messages[index - 1].created_at, message.created_at)) && (
            <div className="chat-day">
              <span>{formatDay(message.created_at)}</span>
            </div>
          )}
          {renderMessage(message)}
        </Fragment>
      ))}
    </div>
  );
}
