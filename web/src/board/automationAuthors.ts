import type { AutomationPerson, BoardView } from "../types.ts";

/** Whose a rule or clean-up is: a team's on a team board (with the team's name when the view has it), else its last saver's. */
export type AutomationOwner = { isTeam: false } | { isTeam: true; teamName: string | null };

/** Who owns the automation of the board, from the board view the client has. */
export function automationOwnerOf(view: Pick<BoardView, "board" | "teams">): AutomationOwner {
  const teamId = view.board.owner_team_id;
  if (!teamId) return { isTeam: false };
  const team = view.teams.find((candidate) => candidate.team_id === teamId);
  return { isTeam: true, teamName: team?.name ?? null };
}

/**
 * Who saved a rule or a clean-up. On a personal board it runs with the last saver's rights; on a team
 * board it belongs to the team and keeps running when people leave, and an author who is not a member
 * of the board any more is said so, which is the only nudge to look at it.
 */
export function authorsLine(createdBy: AutomationPerson, updatedBy: AutomationPerson, owner: AutomationOwner, memberIds: ReadonlySet<string>): string {
  const named = (person: AutomationPerson) => (owner.isTeam && !memberIds.has(person.id) ? `${person.name} (no longer on this board)` : person.name);
  const history = createdBy.id === updatedBy.id ? `Set up by ${named(createdBy)}.` : `Set up by ${named(createdBy)}, last changed by ${named(updatedBy)}.`;
  if (owner.isTeam) return `${history} This automation belongs to ${owner.teamName ? `the team «${owner.teamName}»` : "the team"} and keeps running when people leave.`;
  return `${history} It runs with ${updatedBy.name}'s rights.`;
}

/** What the archive lane says archived a card that the clean-up of a team board's list archived, null for any other card. */
export function cleanupArchiverLabel(listId: string | null, view: Pick<BoardView, "lists">): string | null {
  if (!listId) return null;
  const title = view.lists.find((list) => list.id === listId)?.title;
  return title ? `Clean-up of «${title}»` : "Clean-up";
}

/** What the dialog says about a rule or clean-up that does not run, or null when it runs. Only editors get a reason. */
export function pausedLine(
  what: "rule" | "clean-up",
  paused: { paused: boolean; paused_reason?: "inactive" | "not_editor" | "needs_review" },
  updatedBy: AutomationPerson,
): string | null {
  if (!paused.paused) return null;
  if (paused.paused_reason === "needs_review") return `Paused when automation became the team's: save it to start it again.`;
  const why = paused.paused_reason === "inactive" ? "is deactivated" : "can no longer edit this board";
  return `${updatedBy.name} ${why}, so this ${what} does not run. Saving makes it run as you.`;
}
