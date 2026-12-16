import { useEffect } from "react";
import { useBoard } from "./BoardContext";

/** Events often come in bursts (a move sends several); one refetch covers them. */
const REFRESH_DEBOUNCE_MS = 200;

/** Calls `refresh` once after a burst of live board events, for panels that list board data. */
export function useRefreshOnEvent(refresh: () => unknown) {
  const { subscribe } = useBoard();

  useEffect(() => {
    let timer: ReturnType<typeof setTimeout> | undefined;
    const unsubscribe = subscribe(() => {
      clearTimeout(timer);
      timer = setTimeout(() => void refresh(), REFRESH_DEBOUNCE_MS);
    });
    return () => {
      unsubscribe();
      clearTimeout(timer);
    };
  }, [subscribe, refresh]);
}
