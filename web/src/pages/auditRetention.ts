/** What the server says to a group-given admin who shortens the audit log's retention. */
export const SHORTENING_REFUSED = "only a local admin can shorten the retention of the audit log";

/** Whether `next` days (0 is for ever) keep entries for less time than `current` does. */
export function isShortening(current: number, next: number): boolean {
  return next !== 0 && (current === 0 || next < current);
}
