/** The pause before asking again after the given number of failed attempts: 2 s, 4 s, 8 s, ... up to 30 s. */
export function retryDelayMs(failedAttempts: number): number {
  return Math.min(2000 * 2 ** failedAttempts, 30000);
}
