import { createContext, useContext, useEffect, useState, type ReactNode } from "react";

interface OpenBoardValue {
  boardId: string | undefined;
  setBoardId: (boardId: string | undefined) => void;
}

const OpenBoardContext = createContext<OpenBoardValue>({ boardId: undefined, setBoardId: () => {} });

/**
 * Tells the parts around the page (chat, search) which board is open. The address cannot: it
 * shows the board's slug for members, and these parts need the id.
 */
export function OpenBoardProvider({ children }: { children: ReactNode }) {
  const [boardId, setBoardId] = useState<string>();
  return <OpenBoardContext.Provider value={{ boardId, setBoardId }}>{children}</OpenBoardContext.Provider>;
}

export const useOpenBoardId = () => useContext(OpenBoardContext).boardId;

/** Called by the board's route while it shows the board with this id. */
export function useAnnounceOpenBoard(boardId: string | undefined) {
  const { setBoardId } = useContext(OpenBoardContext);
  useEffect(() => {
    setBoardId(boardId);
    return () => setBoardId(undefined);
  }, [boardId, setBoardId]);
}
