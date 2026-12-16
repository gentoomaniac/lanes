import { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { useMatch } from "react-router";
import { api, clientId } from "../api";
import { newestRequestGuard } from "../newestRequest";
import { followChat, RESYNC } from "../liveEvents";
import { OPEN_CHAT_EVENT } from "../notifications/NotificationBell";
import type { ChatChannel, ChatEvent } from "./types";

const OPEN_KEY = "lanes.chat.open";
const CHANNEL_KEY = "lanes.chat.channel";
/** Events come in bursts (a message, then the read marker); one reload serves them all. */
const REFRESH_DELAY_MS = 200;

// localStorage may be missing or throw (private windows, blocked site data); chat then simply
// forgets its state.
function readStored(key: string): string | null {
  try {
    return localStorage.getItem(key);
  } catch {
    return null;
  }
}

function writeStored(key: string, value: string | null) {
  try {
    if (value === null) localStorage.removeItem(key);
    else localStorage.setItem(key, value);
  } catch {
    // see readStored
  }
}

interface Chat {
  /** Null until the first answer arrived. */
  channels: ChatChannel[] | null;
  unread: number;
  unreadMentions: number;
  isOpen: boolean;
  setIsOpen: (isOpen: boolean) => void;
  activeChannel: ChatChannel | null;
  selectChannel: (channelId: string | null) => void;
  /** Reloads the channel list (unread counts), coalescing calls that follow each other. */
  refreshChannels: () => void;
  /** Calls handler for chat events of other tabs, and with RESYNC after an interruption. */
  subscribe: (handler: (event: ChatEvent) => void) => () => void;
}

const ChatContext = createContext<Chat | null>(null);

export function useChat(): Chat {
  const chat = useContext(ChatContext);
  if (!chat) throw new Error("useChat outside ChatProvider");
  return chat;
}

/** Runs handler for every chat event; the latest handler is always the one called. */
export function useChatEvents(handler: (event: ChatEvent) => void) {
  const { subscribe } = useChat();
  const latestHandler = useRef(handler);
  useEffect(() => {
    latestHandler.current = handler;
  });
  useEffect(() => subscribe((event) => latestHandler.current(event)), [subscribe]);
}

/** Holds the user's channels, the panel state and the one event stream of this tab. */
export function ChatProvider({ children }: { children: ReactNode }) {
  const [channels, setChannels] = useState<ChatChannel[] | null>(null);
  const [isOpen, setIsOpenState] = useState(() => readStored(OPEN_KEY) === "1");
  const [activeId, setActiveId] = useState(() => readStored(CHANNEL_KEY));
  const listeners = useRef(new Set<(event: ChatEvent) => void>());
  const refreshTimer = useRef<ReturnType<typeof setTimeout>>();

  const beginChannelsRequest = useMemo(newestRequestGuard, []);
  const loadChannels = useCallback(() => {
    const isNewest = beginChannelsRequest();
    api.get<ChatChannel[]>("/chat/channels").then((loaded) => isNewest() && setChannels(loaded), () => {});
  }, [beginChannelsRequest]);

  const refreshChannels = useCallback(() => {
    clearTimeout(refreshTimer.current);
    refreshTimer.current = setTimeout(loadChannels, REFRESH_DELAY_MS);
  }, [loadChannels]);

  const subscribe = useCallback((handler: (event: ChatEvent) => void) => {
    listeners.current.add(handler);
    return () => void listeners.current.delete(handler);
  }, []);

  useEffect(() => {
    loadChannels();
    const emit = (event: ChatEvent) => listeners.current.forEach((listener) => listener(event));
    const unfollow = followChat((event: ChatEvent & { client_id?: string }) => {
      if (event === RESYNC) {
        loadChannels();
        emit(event);
      } else if (event.type === "channels.changed") {
        refreshChannels();
      } else if (event.type === "typing") {
        emit(event);
      } else if (event.client_id !== clientId) {
        refreshChannels();
        emit(event);
      }
    });
    return () => {
      unfollow();
      clearTimeout(refreshTimer.current);
    };
  }, [loadChannels, refreshChannels]);

  // On a board page its channel is the one to show, once per board visited.
  const boardId = useMatch("/b/:boardId/*")?.params.boardId;
  const preselectedFor = useRef<string>();
  useEffect(() => {
    if (!boardId || !channels || preselectedFor.current === boardId) return;
    preselectedFor.current = boardId;
    const boardChannel = channels.find((channel) => channel.board_id === boardId);
    if (boardChannel) {
      setActiveId(boardChannel.id);
      writeStored(CHANNEL_KEY, boardChannel.id);
    }
  }, [boardId, channels]);

  const setIsOpen = useCallback((value: boolean) => {
    setIsOpenState(value);
    writeStored(OPEN_KEY, value ? "1" : "0");
  }, []);

  const selectChannel = useCallback((channelId: string | null) => {
    setActiveId(channelId);
    writeStored(CHANNEL_KEY, channelId);
  }, []);

  // A chat mention in the notification panel opens its channel.
  useEffect(() => {
    const openChannel = (event: Event) => {
      const channelId = (event as CustomEvent<string | null>).detail;
      if (channelId) selectChannel(channelId);
      setIsOpen(true);
    };
    window.addEventListener(OPEN_CHAT_EVENT, openChannel);
    return () => window.removeEventListener(OPEN_CHAT_EVENT, openChannel);
  }, [selectChannel, setIsOpen]);

  const chat = useMemo<Chat>(
    () => ({
      channels,
      unread: channels?.reduce((sum, channel) => sum + channel.unread, 0) ?? 0,
      unreadMentions: channels?.reduce((sum, channel) => sum + channel.unread_mentions, 0) ?? 0,
      isOpen,
      setIsOpen,
      activeChannel: channels?.find((channel) => channel.id === activeId) ?? null,
      selectChannel,
      refreshChannels,
      subscribe,
    }),
    [channels, isOpen, setIsOpen, activeId, selectChannel, refreshChannels, subscribe],
  );
  return <ChatContext.Provider value={chat}>{children}</ChatContext.Provider>;
}
