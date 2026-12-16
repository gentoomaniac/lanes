/** The ways to look at a board's cards; the board is the default. */
export type BoardViewKind = "board" | "table" | "calendar";

export function parseViewKind(value: string | null): BoardViewKind | null {
  return value === "board" || value === "table" || value === "calendar" ? value : null;
}

// The last view per board and person lives in this browser only: a convenience, never needed.
const storageKey = (userId: string | undefined, boardId: string) => `lanes.view.${userId ?? "visitor"}.${boardId}`;

export function rememberedViewKind(userId: string | undefined, boardId: string): BoardViewKind {
  try {
    return parseViewKind(localStorage.getItem(storageKey(userId, boardId))) ?? "board";
  } catch {
    return "board";
  }
}

export function rememberViewKind(userId: string | undefined, boardId: string, kind: BoardViewKind) {
  try {
    localStorage.setItem(storageKey(userId, boardId), kind);
  } catch {
    // Private windows and blocked storage just forget the choice.
  }
}
