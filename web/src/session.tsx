import { createContext, useCallback, useContext, useEffect, useMemo, useState, type ReactNode } from "react";
import { api, errorMessage, setUnauthorizedHandler } from "./api";
import { dropSavedBoardsWithoutAccess, syncWorker } from "./offlineSaving";
import { useOnline } from "./online";
import { isLogoutPending, LOGGING_OUT_ERROR, onLogoutPendingChange, setLogoutPending } from "./pendingLogout";
import { DEFAULT_THEME, applyResolvedTheme, parseTheme, resolveTheme, themeString, usableTheme, type ThemeSpec } from "./theme/engine";
import { forgetThemeInAddress, themeFromAddress } from "./theme/share";
import type { RegistrationInfo, Theme, User } from "./types";

interface Session {
  /** Null when logged out. */
  user: User | null;
  /** True until the first /me answer arrived. */
  isLoading: boolean;
  setUser: (user: User | null) => void;
  logout: () => Promise<void>;
  /** Set when a logout could not be made durable; the login page shows it. */
  logoutNotice: string;
  /** The colour theme of the instance, for people who picked none ("" is the built-in one). */
  instanceColorTheme: string;
  setInstanceColorTheme: (theme: string) => void;
  /** A theme shown for a look (a shared link) that is not saved; null when there is none. */
  previewTheme: ThemeSpec | null;
  setPreviewTheme: (theme: ThemeSpec | null) => void;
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

/** The theme in use: a preview, else the user's own, else the instance's, else the built-in one. */
export function effectiveTheme(user: User | null, instanceColorTheme: string, previewTheme: ThemeSpec | null): ThemeSpec {
  return previewTheme ?? usableTheme(parseTheme(user?.color_theme ?? "")) ?? usableTheme(parseTheme(instanceColorTheme)) ?? DEFAULT_THEME;
}

/** Sets data-theme and the theme variables on <html>; "system" follows prefers-color-scheme live. */
function useAppliedTheme(mode: Theme, theme: ThemeSpec, isReady: boolean) {
  const key = themeString(theme);
  const resolved = useMemo(() => resolveTheme(parseTheme(key) ?? DEFAULT_THEME), [key]);
  useEffect(() => {
    // Until the user is known the first paint, from the stored copy of the theme, stays.
    if (!isReady) return;
    const media = window.matchMedia("(prefers-color-scheme: dark)");
    const apply = () => applyResolvedTheme(resolved, mode === "dark" || (mode === "system" && media.matches), mode);
    apply();
    media.addEventListener("change", apply);
    return () => media.removeEventListener("change", apply);
  }, [mode, resolved, isReady]);
}

export function SessionProvider({ children }: { children: ReactNode }) {
  const [user, setUser] = useState<User | null>(null);
  const [isLoading, setIsLoading] = useState(true);
  const [logoutNotice, setLogoutNotice] = useState("");
  const [instanceColorTheme, setInstanceColorTheme] = useState("");
  const [isInstanceKnown, setIsInstanceKnown] = useState(false);
  const [previewTheme, setPreviewTheme] = useState<ThemeSpec | null>(themeFromAddress);

  useAppliedTheme(user?.theme ?? "system", effectiveTheme(user, instanceColorTheme, previewTheme), !isLoading && isInstanceKnown);

  // The first render has read the link, before the router can redirect a logged-out visitor.
  useEffect(forgetThemeInAddress, []);

  useEffect(() => {
    api.get<RegistrationInfo>("/auth/registration").then(
      (info) => setInstanceColorTheme(info.default_color_theme),
      () => {},
    ).finally(() => setIsInstanceKnown(true));
  }, []);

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

  // Boards saved for offline reading that the user lost access to meanwhile are deleted as soon as
  // the app is online (the worker was told who is logged in by the effect above, which runs first).
  useEffect(() => {
    if (!isLoading && userId && !isOffline) void dropSavedBoardsWithoutAccess();
  }, [isLoading, userId, isOffline]);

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

  const session = useMemo(() => ({ user, isLoading, setUser, logout, logoutNotice, instanceColorTheme, setInstanceColorTheme, previewTheme, setPreviewTheme }), [user, isLoading, logout, logoutNotice, instanceColorTheme, previewTheme]);
  return <SessionContext.Provider value={session}>{children}</SessionContext.Provider>;
}
