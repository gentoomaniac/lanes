import { createContext, useContext, type Dispatch, type SetStateAction } from "react";
import { errorMessage } from "../api";
import type { BoardViewKind } from "../cardviews/viewKind";
import type { ActivityVisibility, Board, BoardView, CardSummary } from "../types";
import type { CardFilter } from "./filter";
import type { BoardEvent } from "./liveUpdates";

/** The board fields a member may change, as the PATCH /boards/{id} body takes them. */
export type BoardPatch = Partial<Pick<Board, "title" | "background" | "visibility" | "is_template" | "show_archive_lane">> & {
  activity_visibility?: Partial<ActivityVisibility>;
};

export interface BoardContextValue {
  view: BoardView;
  /** Owners and editors may change lists and cards; viewers, readers and logged-out visitors may not. */
  canEdit: boolean;
  /** Only the owner deletes the board, changes its visibility and transfers it. */
  isOwner: boolean;
  /** Only members of the board (not mere readers) can watch it, its lists and cards. */
  canWatch: boolean;
  setView: Dispatch<SetStateAction<BoardView>>;
  /** Changes the board and merges the answer into the view. Throws when the server refuses. */
  patchBoard: (patch: BoardPatch) => Promise<void>;
  /** Refetches the board, e.g. after the server renumbered positions or a change failed. */
  reload: () => Promise<void>;
  showError: (message: string) => void;
  /** How the board's cards are shown: as lanes, a table or a calendar (`?view=`, else the last one used on this board). */
  viewKind: BoardViewKind;
  setViewKind: (kind: BoardViewKind) => void;
  /** The card filter from the URL; cards it does not match are hidden. */
  filter: CardFilter;
  setFilter: (filter: CardFilter) => void;
  isFiltering: boolean;
  isCardShown: (card: CardSummary) => boolean;
  /** The board settings dialog: null while closed; `section` scrolls it to the members. */
  settings: { section?: "people" } | null;
  setSettings: (settings: { section?: "people" } | null) => void;
  /** Where the open archive panel was opened from, null while it is closed. The panel from the settings can go back there. */
  archiveOrigin: "settings" | "lane" | null;
  setArchiveOrigin: (origin: "settings" | "lane" | null) => void;
  /** Bumps when archived cards or lists came or went in this tab (not told by the live stream); the archive lane and panel refetch. */
  archiveVersion: number;
  archiveChanged: () => void;
  /** Whether the activity side panel is open; it and the archive panel take the same place, so opening one closes the other. */
  isActivityOpen: boolean;
  setActivityOpen: (isOpen: boolean) => void;
  /** Calls listener with every live event (and resyncs) until the returned function is called. */
  subscribe: (listener: (event: BoardEvent) => void) => () => void;
}

export const BoardContext = createContext<BoardContextValue | null>(null);

export function useBoard(): BoardContextValue {
  const board = useContext(BoardContext);
  if (!board) throw new Error("useBoard outside BoardPage");
  return board;
}

/** Returns a function that runs an API action and shows a failure as a toast instead of throwing. */
export function useAttempt(): (action: () => Promise<unknown>) => Promise<void> {
  const { showError } = useBoard();
  return async (action) => {
    try {
      await action();
    } catch (e) {
      showError(errorMessage(e));
    }
  };
}
