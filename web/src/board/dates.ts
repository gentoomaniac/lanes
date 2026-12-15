const SOON_MS = 24 * 60 * 60 * 1000;

export type DueState = "done" | "overdue" | "soon" | "later";

export function dueState(dueAt: string, isComplete: boolean, now = Date.now()): DueState {
  if (isComplete) return "done";
  const remainingMs = new Date(dueAt).getTime() - now;
  if (remainingMs < 0) return "overdue";
  return remainingMs <= SOON_MS ? "soon" : "later";
}

export function formatDate(iso: string): string {
  return new Date(iso).toLocaleDateString(undefined, { month: "short", day: "numeric" });
}

export function formatDateTime(iso: string): string {
  return new Date(iso).toLocaleString(undefined, { dateStyle: "medium", timeStyle: "short" });
}

/** ISO timestamp to the value format of <input type="datetime-local"> (local time). */
export function toInputValue(iso: string | null): string {
  if (!iso) return "";
  const date = new Date(iso);
  const local = new Date(date.getTime() - date.getTimezoneOffset() * 60_000);
  return local.toISOString().slice(0, 16);
}

export function fromInputValue(value: string): string | null {
  return value ? new Date(value).toISOString() : null;
}
