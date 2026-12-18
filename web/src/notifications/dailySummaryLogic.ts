// What the "Summary email" block of the settings shows and does, decided apart from React so that
// it can be tested; see "Daily summary mail" in docs/design.md.

import type { NotificationSettings } from "./types";

export type SummaryFrequency = "daily" | "weekdays" | "weekly";

export const FREQUENCIES: { value: SummaryFrequency; label: string }[] = [
  { value: "daily", label: "Every day" },
  { value: "weekdays", label: "Monday to Friday" },
  { value: "weekly", label: "Once a week" },
];

/** ISO weekdays, as the server counts them: 1 is Monday, 7 is Sunday. */
export const WEEKDAYS = ["Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday", "Sunday"].map((label, i) => ({ value: i + 1, label }));

/** The most boards a summary can be limited to. */
export const MAX_BOARDS = 100;

export const SOON_DAYS = { min: 1, max: 14 };

/** The days typed in the field of the due soon range, as a whole number in range; null for nothing usable (empty, a fraction, out of range). */
export function soonDaysOf(typed: string | null): number | null {
  if (typed === null || typed.trim() === "") return null;
  const days = Number(typed);
  return Number.isInteger(days) && days >= SOON_DAYS.min && days <= SOON_DAYS.max ? days : null;
}

export type SummaryState =
  /** The server cannot send summaries: mail is not set up, or an admin turned them off. */
  | "unavailable"
  | "on"
  /** The mail server refused the address for good and the summary was turned off. */
  | "refused"
  /** Off, and turning it on first mails a confirmation link. */
  | "unconfirmed"
  | "off";

export function summaryState(settings: NotificationSettings): SummaryState {
  if (!settings.daily_summary_available) return "unavailable";
  if (settings.daily_summary) return "on";
  if (settings.mail_refused) return "refused";
  return settings.mail_confirmed ? "off" : "unconfirmed";
}

/** The time zone of this browser, which the summary is scheduled in unless the person types another. */
export function browserTimeZone(): string {
  return Intl.DateTimeFormat().resolvedOptions().timeZone;
}

/** The browser's zone when it differs from the saved one (a journey, a moved laptop), else null. */
export function zoneOffer(settings: NotificationSettings, browserZone: string): string | null {
  return browserZone && settings.daily_summary_time_zone !== browserZone ? browserZone : null;
}

/** What the page sends to turn the summary on: the zone of the browser, unless one is saved already. */
export function turnOnRequest(settings: NotificationSettings, browserZone: string): Partial<NotificationSettings> {
  return { daily_summary: true, daily_summary_time_zone: settings.daily_summary_time_zone && settings.daily_summary_zone_valid ? settings.daily_summary_time_zone : browserZone };
}

/** Whether the browser shows times with AM and PM. */
export function uses12Hours(locale?: string): boolean {
  const cycle = new Intl.DateTimeFormat(locale, { hour: "numeric" }).resolvedOptions().hourCycle;
  return cycle === "h12" || cycle === "h11";
}

/** "07:00" or "7:00 AM": a whole hour as the person reads the clock. */
export function hourLabel(hour: number, is12Hour: boolean): string {
  if (!is12Hour) return `${String(hour).padStart(2, "0")}:00`;
  return `${hour % 12 || 12}:00 ${hour < 12 ? "AM" : "PM"}`;
}

export type SectionKey = "daily_summary_overdue" | "daily_summary_due" | "daily_summary_soon" | "daily_summary_changed" | "daily_summary_notifications";

export const SECTION_KEYS: SectionKey[] = ["daily_summary_overdue", "daily_summary_due", "daily_summary_soon", "daily_summary_changed", "daily_summary_notifications"];

/** The last section that is on cannot be switched off: a summary without a section says nothing. */
export function canSwitchOff(settings: NotificationSettings, key: SectionKey): boolean {
  return SECTION_KEYS.some((other) => other !== key && settings[other]);
}

/** "Due today", which a weekly summary reads as "Due this week". */
export function dueLabel(frequency: SummaryFrequency): string {
  return frequency === "weekly" ? "Due this week" : "Due today";
}

export interface PickableBoard {
  id: string;
  title: string;
  archived?: boolean;
}

/** The boards whose title has the query in it, in any case. */
export function filterBoards(boards: PickableBoard[], query: string): PickableBoard[] {
  const needle = query.trim().toLowerCase();
  return needle ? boards.filter((board) => board.title.toLowerCase().includes(needle)) : boards;
}

/** The picked boards with the board added or taken out; at the cap nothing is added. */
export function toggleBoard(picked: string[], id: string): string[] {
  if (picked.includes(id)) return picked.filter((other) => other !== id);
  return picked.length >= MAX_BOARDS ? picked : [...picked, id];
}

/** The note under the picker while "only these boards" has no board, which makes the server send nothing. */
export function emptySelectionNote(settings: NotificationSettings): string {
  return !settings.daily_summary_all_boards && settings.daily_summary_boards.length === 0 ? "No board is selected, so no summary is sent." : "";
}

/** The boards to list: the member boards, and the picked ones that are archived, marked so. */
export function pickerBoards(open: PickableBoard[], archived: PickableBoard[], picked: string[]): PickableBoard[] {
  const keptArchived = archived.filter((board) => picked.includes(board.id)).map((board) => ({ ...board, archived: true }));
  return [...open, ...keptArchived];
}
