import { createContext, useCallback, useContext, useEffect, useMemo, useState, type ReactNode } from "react";
import { api, errorMessage, setUnauthorizedHandler } from "./api";
import { syncWorker } from "./offlineSaving";
import { useOnline } from "./online";
import { isLogoutPending, LOGGING_OUT_ERROR, onLogoutPendingChange, setLogoutPending } from "./pendingLogout";
import type { Theme, User } from "./types";

interface Session {
  /** Null when logged out. */
  user: User | null;
  /** True until the first /me answer arrived. */
  isLoading: boolean;
  setUser: (user: User | null) => void;
  logout: () => Promise<void>;
  /** Set when a logout could not be made durable; the login page shows it. */
  logoutNotice: string;
}

const LOGOUT_TIMEOUT_MS = 5000;
const LOGOUT_NOTICE = "You are logged out here, but the logout is not complete until you are back online.";

/** Ends the session on the server and, once that worked, the pending logout. */
async function finishPendingLogout() {
  try {
    await api.post("/auth/logout");
    await setLogoutPending(false);
  } catch {
    // it stays pending and is tried again at the next start or reconnect
  }
}

const SessionContext = createContext<Session | null>(null);

export function useSession(): Session {
  const session = useContext(SessionContext);
  if (!session) throw new Error("useSession outside SessionProvider");
  return session;
}

/** Sets data-theme on <html>; "system" follows prefers-color-scheme live. */
function useAppliedTheme(theme: Theme) {
  useEffect(() => {
    const media = window.matchMedia("(prefers-color-scheme: dark)");
    const apply = () => {
      const isDark = theme === "dark" || (theme === "system" && media.matches);
      document.documentElement.dataset.theme = isDark ? "dark" : "light";
    };
    apply();
    media.addEventListener("change", apply);
    return () => media.removeEventListener("change", apply);
  }, [theme]);
}

export function SessionProvider({ children }: { children: ReactNode }) {
  const [user, setUser] = useState<User | null>(null);
  const [isLoading, setIsLoading] = useState(true);
  const [logoutNotice, setLogoutNotice] = useState("");

  useAppliedTheme(user?.theme ?? "system");

  useEffect(() => {
    // Any 401, of a read or a change, ends the login and what the device saved of it.
    setUnauthorizedHandler(() => {
      void syncWorker(null);
      setUser(null);
    });
    if (isLogoutPending()) {
      // The last logout never reached the server; the session cookie may still be valid.
      setIsLoading(false);
      return;
    }
    api
      .get<User>("/me")
      .then(setUser)
      .catch((error) => {
        setUser(null);
        // The worker knows of a pending logout that this page lost (it could not store it).
        if (errorMessage(error) === LOGGING_OUT_ERROR) void setLogoutPending(true).then(finishPendingLogout);
      })
      .finally(() => setIsLoading(false));
  }, []);

  // The worker learns who is logged in, once /me has answered (before that nobody is known).
  const userId = user?.id ?? null;
  useEffect(() => {
    if (!isLoading) void syncWorker(userId);
  }, [isLoading, userId]);

  // A logout that could not reach the server (offline) is finished as soon as there is a connection.
  const { isOffline } = useOnline();
  useEffect(() => {
    if (!isOffline && isLogoutPending()) void finishPendingLogout();
  }, [isOffline]);

  // Another tab logging out logs this one out at once.
  useEffect(() => onLogoutPendingChange((isPending) => isPending && setUser(null)), []);

  // The device is logged out and cleared first, and the logout is marked as pending before the
  // request goes out: a slow, failed or never sent request (offline) must neither delay it nor
  // lose it. The app stays logged out until the server has agreed.
  const logout = useCallback(async () => {
    const isStored = await setLogoutPending(true);
    await syncWorker(null);
    setUser(null);
    const isEnded = await Promise.race([api.post("/auth/logout").then(() => true), new Promise<boolean>((resolve) => setTimeout(resolve, LOGOUT_TIMEOUT_MS, false))]).catch(() => false);
    if (isEnded) await setLogoutPending(false);
    else if (!isStored) setLogoutNotice(LOGOUT_NOTICE);
  }, []);

  const session = useMemo(() => ({ user, isLoading, setUser, logout, logoutNotice }), [user, isLoading, logout, logoutNotice]);
  return <SessionContext.Provider value={session}>{children}</SessionContext.Provider>;
}
