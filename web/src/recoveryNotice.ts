// A login with a recovery code leaves a notice, shown above the page until it is dismissed: how
// many codes are left. It is memory only, never saved, so it is gone with the tab.

import { useSyncExternalStore } from "react";

let codesLeft: number | null = null;
const listeners = new Set<() => void>();

function emit() {
  listeners.forEach((listener) => listener());
}

/** Called by the login that used a recovery code, with the number the server says is left. */
export function announceRecoveryCodeUse(left: number) {
  codesLeft = left;
  emit();
}

export function dismissRecoveryNotice() {
  codesLeft = null;
  emit();
}

/** The number of recovery codes left after a login that used one, null when there is nothing to tell. */
export function useRecoveryCodesLeft(): number | null {
  return useSyncExternalStore(
    (listener) => {
      listeners.add(listener);
      return () => listeners.delete(listener);
    },
    () => codesLeft,
  );
}
