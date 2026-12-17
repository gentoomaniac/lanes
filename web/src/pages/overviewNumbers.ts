import type { DeliveryCounts, WindowCounts } from "../types";

/** "3 ok, 1 failed" for the logins of one window. */
export function loginsText(succeeded: number, failed: number): string {
  return `${succeeded} ok, ${failed} failed`;
}

/** "5 sent, 1 failed, 0 dropped" for the deliveries of one channel in one window. */
export function deliveriesText(counts: DeliveryCounts, window: keyof WindowCounts): string {
  return `${counts.sent[window]} sent, ${counts.failed[window]} failed, ${counts.dropped[window]} dropped`;
}
