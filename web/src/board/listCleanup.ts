// The clean-up of a list: its days, the request that saves them and what the list shows of it; see
// "List automation", "Clean-up after N days" in docs/design.md. With the .ts extension on imports:
// the node test runner imports this file.
import type { List, ListCleanup } from "../types.ts";

export const MIN_CLEANUP_DAYS = 1;
export const MAX_CLEANUP_DAYS = 365;
/** What the field offers for a list that has no clean-up yet. */
export const DEFAULT_CLEANUP_DAYS = 30;

/** The days a text field holds, null when it is not a whole number in the range the server accepts. */
export function cleanupDaysOf(text: string): number | null {
  if (!/^\d+$/.test(text.trim())) return null;
  const days = Number(text);
  return days >= MIN_CLEANUP_DAYS && days <= MAX_CLEANUP_DAYS ? days : null;
}

/** The body of PUT /lists/{id}/cleanup. */
export function cleanupRequest(days: number): { days: number } {
  return { days };
}

/** The path that counts the cards a clean-up of the days would archive now. */
export function cleanupPreviewPath(listId: string, days: number): string {
  return `/lists/${listId}/cleanup/preview?days=${days}`;
}

/** The sentence under the field: how many cards the days would archive right away. */
export function previewText(count: number): string {
  return `${count} ${count === 1 ? "card" : "cards"} would be archived right away`;
}

/** What to ask before saving when the clean-up would archive cards at once; null when it would not. */
export function saveQuestion(count: number, days: number): { title: string; message: string; confirmLabel: string; danger: boolean } | null {
  if (count === 0) return null;
  return {
    title: "Archive cards right away?",
    message: `Archive ${count} ${count === 1 ? "card" : "cards"} right away and keep cleaning this list after ${days} ${days === 1 ? "day" : "days"}? Archived cards can be restored.`,
    confirmLabel: "Save clean-up",
    danger: true,
  };
}

/**
 * Whether saving may go on. The count is asked for now, whatever the preview on the screen says, so
 * that cards that came in or aged meanwhile are not archived without the question.
 */
export async function isSaveConfirmed(
  fetchCount: () => Promise<number>,
  days: number,
  confirm: (question: NonNullable<ReturnType<typeof saveQuestion>>) => Promise<boolean>,
): Promise<boolean> {
  const question = saveQuestion(await fetchCount(), days);
  return question === null || confirm(question);
}

/** What of the clean-up a live update has to change for the dialog to say that somebody else changed it. */
export function cleanupSignature(cleanup: ListCleanup | null): string {
  return JSON.stringify(cleanup && [cleanup.updated_by.id, cleanup.days]);
}

/** The flags of the board view's list that the clean-up sets. */
export function cleanupFlags(cleanup: ListCleanup | null): Pick<List, "cleanup_days" | "cleanup_paused"> {
  return { cleanup_days: cleanup?.days ?? null, cleanup_paused: cleanup?.paused ?? false };
}

/** Whether the list has an automation of either kind, which the bolt in its header shows. */
export function hasAutomationMark(list: Pick<List, "has_automation" | "cleanup_days">): boolean {
  return Boolean(list.has_automation) || list.cleanup_days != null;
}

/** The title of the bolt: what applies to the list, or that it is paused. */
export function automationMarkTitle(list: Pick<List, "has_automation" | "automation_paused" | "cleanup_days" | "cleanup_paused">): string {
  if (list.automation_paused || list.cleanup_paused) return "Automation: paused, the person who set it up can no longer edit this board";
  const applies = [];
  if (list.has_automation) applies.push("runs when a card is added");
  if (list.cleanup_days != null) applies.push(`archives cards after ${list.cleanup_days} ${list.cleanup_days === 1 ? "day" : "days"} in the list`);
  return `Automation: ${applies.join("; ")}`;
}
