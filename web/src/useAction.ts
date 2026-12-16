import { useState } from "react";
import { errorMessage } from "./api";

/**
 * Runs API actions for a form or a settings section and keeps their error and busy state:
 * a refusal (e.g. a 409) is shown inline (see FormError) instead of thrown. `onDone` runs after
 * an action succeeded, e.g. to reload what the action changed; a failure in it is shown as well.
 */
export function useAction(onDone?: () => unknown) {
  const [error, setError] = useState("");
  const [isBusy, setIsBusy] = useState(false);

  /** Clears the error, runs the action and says whether it succeeded. */
  const run = async (action: () => Promise<unknown>): Promise<boolean> => {
    setError("");
    setIsBusy(true);
    try {
      await action();
      await onDone?.();
      return true;
    } catch (e) {
      setError(errorMessage(e));
      return false;
    } finally {
      setIsBusy(false);
    }
  };

  return { run, error, setError, isBusy };
}
