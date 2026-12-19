import type { Board, BoardGroups } from "./types";

/**
 * The boards of `GET /boards` as one list: personal, team, shared and template boards, once each.
 * Starred and recent only repeat boards of those groups.
 */
export function boardsOfGroups(groups: BoardGroups): Board[] {
  const all = [
    ...groups.personal,
    ...groups.teams.flatMap((group) => group.boards),
    ...groups.shared,
    ...groups.templates,
  ];
  const seen = new Set<string>();
  return all.filter((board) => !seen.has(board.id) && seen.add(board.id));
}
