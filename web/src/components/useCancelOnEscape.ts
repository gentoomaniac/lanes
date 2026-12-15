import { useEffect } from "react";

/**
 * Escape cancels this dialog and nothing else. It listens in the capture phase and stops the
 * event, so a dialog opened over another one (board settings, profile) does not close it too.
 */
export function useCancelOnEscape(onCancel: () => void) {
  useEffect(() => {
    const cancelOnEscape = (event: KeyboardEvent) => {
      if (event.key !== "Escape") return;
      event.stopPropagation();
      onCancel();
    };
    window.addEventListener("keydown", cancelOnEscape, true);
    return () => window.removeEventListener("keydown", cancelOnEscape, true);
  }, [onCancel]);
}
