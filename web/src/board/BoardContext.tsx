import { createContext, useContext, type Dispatch, type SetStateAction } from "react";
import { errorMessage } from "../api";
import type { BoardViewKind } from "../cardviews/viewKind";
import type { ActivityVisibility, Board, BoardView, CardSummary } from "../types";
import type { CardFilter } from "./filter";
import type { BoardEvent } from "./liveUpdates";

/** The board fields a member may change, as the PATCH /boards/{id} body takes them. */
export type BoardPatch = Partial<Pick<Board, "title" | "background" | "color_theme" | "visibility" | "is_template" | "show_archive_lane" | "show_covers" | "link_previews_enabled" | "slug">> & {
  activity_visibility?: Partial<ActivityVisibility>;
};

export interface BoardContextValue {
  /**
   * "inbox" for the personal inbox, whose page provides the same context to the card dialog: its
   * cards have no labels, members, links, reactions or watching, and no board to go back to
   * (see "Personal inbox" in docs/design.md). The parts of the dialog that call those routes read this.
   */
  kind: "board" | "inbox";
  view: BoardView;
  /** Owners and editors may change lists and cards; viewers, readers and logged-out visitors may not. */
  canEdit: boolean;
  /** Only the owner deletes the board, changes its visibility and transfers it. */
  isOwner: boolean;
  /** Only members of the board (not mere readers) can watch it, its lists and cards. */
  canWatch: boolean;
  /** Changes the loaded view; like the board page, it ignores updates that arrive while no board is loaded. */
  setView: Dispatch<SetStateAction<BoardView>>;
  /** Changes the board and merges the answer into the view. Throws when the server refuses. */
  patchBoard: (patch: BoardPatch) => Promise<void>;
  /** Refetches the board, e.g. after the server renumbered positions or a change failed. */
  reload: () => Promise<void>;
  /** Marks the moment of a change of one's own; tells whether no refetch of the board began since (see newestRequest.ts). */
  markBoardRequest: () => () => boolean;
  showError: (message: string) => void;
  /** Bumps when archived cards or lists came or went in this tab (not told by the live stream); the archive lane and panel refetch. */
  archiveVersion: number;
  archiveChanged: () => void;
  /** Calls listener with every live event (and resyncs) until the returned function is called. */
  subscribe: (listener: (event: BoardEvent) => void) => () => void;
  /** The inbox page offers the card dialog a way to move the card to a board; a board has none. */
  moveToBoard?: (card: { id: string; title: string }) => void;
}

export const BoardContext = createContext<BoardContextValue | null>(null);

/** How the board shows its cards; both parts live in the URL, so they change without the board data changing. */
export interface BoardDisplayContextValue {
  /** As lanes, a table or a calendar (`?view=`, else the last one used on this board). */
  viewKind: BoardViewKind;
  setViewKind: (kind: BoardViewKind) => void;
  /** The card filter from the URL; cards it does not match are hidden. */
  filter: CardFilter;
  setFilter: (filter: CardFilter) => void;
  isFiltering: boolean;
  isCardShown: (card: CardSummary) => boolean;
}

export const BoardDisplayContext = createContext<BoardDisplayContextValue | null>(null);

export function useBoardDisplay(): BoardDisplayContextValue {
  const display = useContext(BoardDisplayContext);
  if (!display) throw new Error("useBoardDisplay outside BoardPage");
  return display;
}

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
