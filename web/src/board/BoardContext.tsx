import { createContext, useContext, type Dispatch, type SetStateAction } from "react";
import type { BoardView } from "../types";

export interface BoardContextValue {
  view: BoardView;
  /** Admins and members may change lists and cards; observers and logged-out visitors may not. */
  canEdit: boolean;
  isAdmin: boolean;
  setView: Dispatch<SetStateAction<BoardView>>;
  /** Refetches the board, e.g. after the server renumbered positions or a change failed. */
  reload: () => Promise<void>;
  showError: (message: string) => void;
}

export const BoardContext = createContext<BoardContextValue | null>(null);

export function useBoard(): BoardContextValue {
  const board = useContext(BoardContext);
  if (!board) throw new Error("useBoard outside BoardPage");
  return board;
}
