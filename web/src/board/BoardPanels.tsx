import { createContext, useContext, useMemo, useState, type ReactNode } from "react";

type ArchiveOrigin = "settings" | "lane";

interface BoardPanelsValue {
  /** The board settings dialog: null while closed; `section` scrolls it to the members. */
  settings: { section?: "people" } | null;
  setSettings: (settings: { section?: "people" } | null) => void;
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
 * Holds which dialog and side panel of the board are open. The state lives here, below the
 * board page, so that opening or closing a panel does not render the lanes again.
 */
export function BoardPanelsProvider({ children }: { children: ReactNode }) {
  const [settings, setSettings] = useState<BoardPanelsValue["settings"]>(null);
  const [archiveOrigin, setArchiveOriginState] = useState<ArchiveOrigin | null>(null);
  const [isActivityOpen, setIsActivityOpen] = useState(false);

  const panels = useMemo<BoardPanelsValue>(
    () => ({
      settings,
      setSettings,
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
    [settings, archiveOrigin, isActivityOpen],
  );

  return <BoardPanelsContext.Provider value={panels}>{children}</BoardPanelsContext.Provider>;
}
