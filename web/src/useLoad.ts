import { useCallback, useEffect, useMemo, useState, type Dispatch, type SetStateAction } from "react";
import { api, errorMessage } from "./api";
import { newestRequestGuard } from "./newestRequest";

export interface Load<Data> {
  data: Data;
  setData: Dispatch<SetStateAction<Data>>;
  /** Shown by the sites that show it; the data of an earlier answer is kept. */
  error: string;
  reload: () => Promise<void>;
}

/**
 * Loads `path` when the component shows and whenever the path changes, and again on `reload`.
 * `data` is `initial` (null without it, which then means "not loaded yet") until the first
 * answer arrives. Only the newest request counts, so a slow answer for an old path or an
 * earlier reload never overwrites a newer one. When the path changes, the previous data and
 * error stay until the new answer arrives. A null path loads nothing, and switching to it makes
 * an answer still on its way be ignored.
 */
export function useLoad<T>(path: string | null): Load<T | null>;
export function useLoad<T>(path: string | null, initial: T): Load<T>;
export function useLoad<T>(path: string | null, initial: T | null = null): Load<T | null> {
  const [data, setData] = useState<T | null>(initial);
  const [error, setError] = useState("");
  const beginRequest = useMemo(newestRequestGuard, []);

  const reload = useCallback(async () => {
    const isNewest = beginRequest();
    if (path === null) return;
    try {
      const loaded = await api.get<T>(path);
      if (!isNewest()) return;
      setData(loaded);
      setError("");
    } catch (e) {
      if (isNewest()) setError(errorMessage(e));
    }
  }, [path, beginRequest]);

  useEffect(() => {
    void reload();
  }, [reload]);

  return { data, setData, error, reload };
}
