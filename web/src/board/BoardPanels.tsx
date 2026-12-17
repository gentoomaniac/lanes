import { createContext, useContext, useEffect, useMemo, useState, type ReactNode } from "react";
import { useMatch } from "react-router";

type ArchiveOrigin = "settings" | "lane" | "button";

interface BoardPanelsValue {
  /** Where the open archive panel was opened from, null while it is closed. The panel from the settings can go back there. */
  archiveOrigin: ArchiveOrigin | null;
  setArchiveOrigin: (origin: ArchiveOrigin | null) => void;
  /** Whether the activity side panel is open; it and the archive panel take the same place, so opening one closes the other. */
  isActivityOpen: boolean;
  setActivityOpen: (isOpen: boolean) => void;
}

const BoardPanelsContext = createContext<BoardPanelsValue | null>(null);

export function useBoardPanels(): BoardPanelsValue {
  const panels = useContext(BoardPanelsContext);
  if (!panels) throw new Error("useBoardPanels outside BoardPage");
  return panels;
}

/**
 * Holds which side panel of the board is open. The state lives here, below the
 * board page, so that opening or closing a panel does not render the lanes again.
 */
export function BoardPanelsProvider({ children }: { children: ReactNode }) {
  const [archiveOrigin, setArchiveOriginState] = useState<ArchiveOrigin | null>(null);
  const [isActivityOpen, setIsActivityOpen] = useState(false);
  const isSettingsOpen = useMatch({ path: "/b/:boardId/settings", end: false }) !== null;

  // The settings replace the board, so a panel left open would be waiting there when they close.
  useEffect(() => {
    if (!isSettingsOpen) return;
    setArchiveOriginState(null);
    setIsActivityOpen(false);
  }, [isSettingsOpen]);

  const panels = useMemo<BoardPanelsValue>(
    () => ({
      archiveOrigin,
      setArchiveOrigin: (origin) => {
        setArchiveOriginState(origin);
        if (origin) setIsActivityOpen(false);
      },
      isActivityOpen,
      setActivityOpen: (isOpen) => {
        setIsActivityOpen(isOpen);
        if (isOpen) setArchiveOriginState(null);
      },
    }),
    [archiveOrigin, isActivityOpen],
  );

  return <BoardPanelsContext.Provider value={panels}>{children}</BoardPanelsContext.Provider>;
}
