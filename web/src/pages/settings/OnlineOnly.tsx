import type { ReactNode } from "react";
import { useOnline } from "../../online";

/** For a settings page whose data is never kept for offline reading: says so instead of failing. */
export function OnlineOnly({ what, children }: { what: string; children: ReactNode }) {
  const { isOffline } = useOnline();
  if (isOffline) return <p className="hint">{what} is not available offline.</p>;
  return <>{children}</>;
}
