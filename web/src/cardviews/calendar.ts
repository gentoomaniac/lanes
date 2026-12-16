// Date arithmetic of the calendar view, all in the user's local time zone.

type WeekInfoLocale = Intl.Locale & { getWeekInfo?: () => { firstDay: number }; weekInfo?: { firstDay: number } };

/** First day of the week from the user's locale (0 Sunday ... 6 Saturday); Monday where the browser cannot say. */
export function localeWeekStart(locale = navigator.language): number {
  const info = new Intl.Locale(locale) as WeekInfoLocale;
  // Intl reports 1 (Monday) to 7 (Sunday). Older Chromium has the weekInfo property instead of getWeekInfo().
  const firstDay = (info.getWeekInfo?.() ?? info.weekInfo)?.firstDay ?? 1;
  return firstDay % 7;
}

export function startOfDay(date: Date): Date {
  return new Date(date.getFullYear(), date.getMonth(), date.getDate());
}

export function addDays(date: Date, days: number): Date {
  return new Date(date.getFullYear(), date.getMonth(), date.getDate() + days);
}

/** "2030-05-09" in local time, the key of a calendar cell. */
export function dayKey(date: Date): string {
  const month = String(date.getMonth() + 1).padStart(2, "0");
  const day = String(date.getDate()).padStart(2, "0");
  return `${date.getFullYear()}-${month}-${day}`;
}

export function startOfWeek(date: Date, weekStart: number): Date {
  return addDays(startOfDay(date), -((date.getDay() - weekStart + 7) % 7));
}

/** The days a month grid shows: whole weeks from the one holding the 1st to the one holding the last day. */
export function monthDays(anchor: Date, weekStart: number): Date[] {
  const first = startOfWeek(new Date(anchor.getFullYear(), anchor.getMonth(), 1), weekStart);
  const lastOfMonth = new Date(anchor.getFullYear(), anchor.getMonth() + 1, 0);
  const end = addDays(startOfWeek(lastOfMonth, weekStart), 7);
  const days: Date[] = [];
  for (let day = first; day < end; day = addDays(day, 1)) days.push(day);
  return days;
}

export function weekDays(anchor: Date, weekStart: number): Date[] {
  const first = startOfWeek(anchor, weekStart);
  return Array.from({ length: 7 }, (_, i) => addDays(first, i));
}

/** The API's due range for the shown days: from the first midnight up to, not including, the one after the last day. */
export function rangeOf(days: Date[]): { from: string; to: string } {
  return { from: days[0].toISOString(), to: addDays(days[days.length - 1], 1).toISOString() };
}

/** The same due time of day on another day; a card dropped on a day keeps its hour. */
export function moveToDay(dueAt: string, day: Date): string {
  const due = new Date(dueAt);
  return new Date(day.getFullYear(), day.getMonth(), day.getDate(), due.getHours(), due.getMinutes(), due.getSeconds(), due.getMilliseconds()).toISOString();
}

/** Seven short weekday names starting with weekStart, in the user's language. */
export function weekdayNames(weekStart: number, locale?: string): string[] {
  // 2023-01-01 was a Sunday.
  return Array.from({ length: 7 }, (_, i) => new Date(2023, 0, 1 + ((weekStart + i) % 7)).toLocaleDateString(locale, { weekday: "short" }));
}
