import type { BoardLogItem, BoardView } from "../types";
import { describeChange } from "./card/describeChange.ts";

/** The filters of the board log, in the order of their buttons: the `type` values of GET /api/boards/{id}/log. */
export const LOG_GROUPS = [
  { type: "lists", label: "Lists" },
  { type: "people", label: "People" },
  { type: "cards", label: "Cards" },
  { type: "board", label: "Board" },
  { type: "labels", label: "Labels" },
  { type: "automation", label: "Automation" },
] as const;

export type LogGroup = (typeof LOG_GROUPS)[number]["type"];

const ALL_GROUPS: LogGroup[] = LOG_GROUPS.map(({ type }) => type);

/** The groups the address asks for (`?type=lists,people`): all of them for none, and for names that are no group. */
export function groupsOfSearch(search: string): LogGroup[] {
  const asked = new URLSearchParams(search).get("type")?.split(",") ?? [];
  const known = ALL_GROUPS.filter((group) => asked.includes(group));
  return known.length > 0 ? known : ALL_GROUPS;
}

/** The query string that asks for the groups; none for all of them, which is the plain address. */
export function searchOfGroups(groups: LogGroup[]): string {
  return groups.length === ALL_GROUPS.length ? "" : `?type=${groups.join(",")}`;
}

/** The groups after a click on one of them. The last one shown cannot be hidden: nothing shown is every group. */
export function toggledGroups(shown: LogGroup[], clicked: LogGroup): LogGroup[] {
  const isShown = shown.includes(clicked);
  const after = ALL_GROUPS.filter((group) => (group === clicked ? !isShown : shown.includes(group)));
  return after.length > 0 ? after : ALL_GROUPS;
}

/** What a row of the log says after the name of whoever did it. */
export function describeLogEntry(item: BoardLogItem, view: Pick<BoardView, "lists" | "members" | "labels">): string {
  const data = (item.data ?? {}) as Record<string, string | boolean | null>;
  const person = item.subject_user_name ?? "a removed account";
  const team = item.subject_team_name ? `the team "${item.subject_team_name}"` : "a team";
  switch (item.kind) {
    case "board_member_added":
      return `added ${person} to the board as ${data.role}`;
    case "board_member_removed":
      if (data.reason === "bot_retired") return `${person} left the board because the bot was deleted`;
      return data.left ? "left the board" : `removed ${person} from the board`;
    case "board_member_role_changed":
      return `changed the role of ${person} from ${data.from} to ${data.to}`;
    case "board_team_added":
      return `added ${team} to the board as ${data.role}`;
    case "board_team_role_changed":
      return `changed the role of ${team} on the board from ${data.from} to ${data.to}`;
    case "board_team_removed":
      return `removed ${team} from the board`;
    default:
      // A card the log can no longer open (deleted, or moved to a board the reader cannot read) is not linked.
      return describeChange(item, view, item.card_id ? "a card" : "a deleted card");
  }
}
