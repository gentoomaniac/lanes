// Who is typing in a channel or thread, as announced by the typing events (see "Typing
// indicators" in docs/design.md). Pure functions with the clock passed in, so that they can be
// tested.

/** A typing event is only a sign of life: the person is shown until this long after the last one. */
export const TYPING_EXPIRY_MS = 6000;
/**
 * The composer announces typing at most this often. The server drops what comes within 3 seconds,
 * so this is longer to keep network jitter from losing an announcement, and shorter than the
 * expiry, so that a notice never runs out while the person goes on typing.
 */
export const TYPING_SEND_INTERVAL_MS = 4000;

/** The people typing in one channel or thread: user id -> when the notice expires. */
export type Typers = Record<string, number>;

export function recordTyping(typers: Typers, userId: string, nowMs: number): Typers {
  return { ...typers, [userId]: nowMs + TYPING_EXPIRY_MS };
}

/** Takes the user out, for when their message arrived. */
export function clearTyper(typers: Typers, userId: string): Typers {
  if (!(userId in typers)) return typers;
  const { [userId]: _removed, ...rest } = typers;
  return rest;
}

/** Drops the notices that ran out. */
export function pruneTypers(typers: Typers, nowMs: number): Typers {
  return Object.fromEntries(Object.entries(typers).filter(([, expiresAtMs]) => expiresAtMs > nowMs));
}

/** The ids of the people whose notice has not expired, in the order they started typing. */
export function activeTypers(typers: Typers, nowMs: number): string[] {
  return Object.keys(pruneTypers(typers, nowMs));
}

/** When the earliest notice expires, null when there is none. */
export function nextExpiryMs(typers: Typers): number | null {
  const expiries = Object.values(typers);
  return expiries.length > 0 ? Math.min(...expiries) : null;
}

/** What the panel says under the messages: nothing, one name, two names or "Several people". */
export function typingText(names: string[]): string {
  if (names.length === 0) return "";
  if (names.length === 1) return `${names[0]} is typing…`;
  if (names.length === 2) return `${names[0]} and ${names[1]} are typing…`;
  return "Several people are typing…";
}

/** Whether enough time has passed since the last announcement to send another. */
export function isTypingAnnouncementDue(lastSentMs: number | null, nowMs: number): boolean {
  return lastSentMs === null || nowMs - lastSentMs >= TYPING_SEND_INTERVAL_MS;
}
