import { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { api, errorMessage, setUnauthorizedHandler } from "./api";
import { ApiError } from "./httpResult";
import { dropSavedBoardsWithoutAccess, syncWorker } from "./offlineSaving";
import { leavePushForLogout } from "./push/pushStore";
import { providerLogoutUrl, type LogoutAnswer } from "./providerLogout";
import { useOnline } from "./online";
import { retryDelayMs } from "./retryDelay";
import { isLogoutPending, LOGGING_OUT_ERROR, onLogoutPendingChange, setLogoutPending } from "./pendingLogout";
import { themeToShow } from "./theme/boardTheme";
import { DEFAULT_THEME, applyResolvedTheme, parseTheme, resolveTheme, themeString, type ThemeSpec } from "./theme/engine";
import { forgetThemeInAddress, themeFromAddress } from "./theme/share";
import type { RegistrationInfo, Theme, User } from "./types";

interface Session {
  /** Null when logged out. */
  user: User | null;
  /** True until the first /me answer arrived. */
  isLoading: boolean;
  /** True while /me could not be asked (no connection): nobody is known to be logged out then. */
  isUnreachable: boolean;
  setUser: (user: User | null) => void;
  logout: () => Promise<void>;
  /** Ends every session of the user on the server, this one too, and shows the login page. Throws when the server refused. */
  signOutEverywhere: (unlinkProviders: boolean) => Promise<void>;
  /** Set when a logout could not be made durable; the login page shows it. */
  logoutNotice: string;
  /** The colour theme of the instance, for people who picked none ("" is the built-in one). */
  instanceColorTheme: string;
  setInstanceColorTheme: (theme: string) => void;
  /** A theme shown for a look (a shared link) that is not saved; null when there is none. */
  previewTheme: ThemeSpec | null;
  setPreviewTheme: (theme: ThemeSpec | null) => void;
  /** The colour theme of the open board ("" when none is open or it has none), set by the board page. */
  setBoardColorTheme: (theme: string) => void;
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

/**
 * Sets data-theme and the theme variables on <html>; "system" follows prefers-color-scheme live.
 * The first paint of the next visit wears `remembered`, not the shown theme: a board's theme is
 * left out, so it does not flash on pages without a board.
 */
function useAppliedTheme(mode: Theme, theme: ThemeSpec, remembered: ThemeSpec, isReady: boolean) {
  const key = themeString(theme);
  const resolved = useMemo(() => resolveTheme(parseTheme(key) ?? DEFAULT_THEME), [key]);
  const rememberedKey = themeString(remembered);
  const resolvedRemembered = useMemo(() => resolveTheme(parseTheme(rememberedKey) ?? DEFAULT_THEME), [rememberedKey]);
  useEffect(() => {
    // Until the user is known the first paint, from the stored copy of the theme, stays.
    if (!isReady) return;
    const media = window.matchMedia("(prefers-color-scheme: dark)");
    const apply = () => applyResolvedTheme(resolved, mode === "dark" || (mode === "system" && media.matches), mode, resolvedRemembered);
    apply();
    media.addEventListener("change", apply);
    return () => media.removeEventListener("change", apply);
  }, [mode, resolved, resolvedRemembered, isReady]);
}

export function SessionProvider({ children }: { children: ReactNode }) {
  const [user, setUser] = useState<User | null>(null);
  const [isLoading, setIsLoading] = useState(true);
  const [isUnreachable, setIsUnreachable] = useState(false);
  const [logoutNotice, setLogoutNotice] = useState("");
  const [instanceColorTheme, setInstanceColorTheme] = useState("");
  const [isInstanceKnown, setIsInstanceKnown] = useState(false);
  const [previewTheme, setPreviewTheme] = useState<ThemeSpec | null>(themeFromAddress);
  const [boardColorTheme, setBoardColorTheme] = useState("");

  const choices = { previewTheme, boardColorTheme: "", useBoardThemes: user?.use_board_themes ?? true, ownColorTheme: user?.color_theme ?? "", instanceColorTheme };
  useAppliedTheme(user?.theme ?? "system", themeToShow({ ...choices, boardColorTheme }), themeToShow(choices), !isLoading && isInstanceKnown);

  // The first render has read the link, before the router can redirect a logged-out visitor.
  useEffect(forgetThemeInAddress, []);

  useEffect(() => {
    api.get<RegistrationInfo>("/auth/registration").then(
      (info) => setInstanceColorTheme(info.default_color_theme),
      () => {},
    ).finally(() => setIsInstanceKnown(true));
  }, []);

  // Every change of who is logged in (a login, a logout, a 401, a profile update, another /me
  // request) invalidates the /me requests on their way: an answer that left before it must not
  // bring back a user the app has since dropped, nor republish that identity to the worker.
  const authVersion = useRef(0);
  const userRef = useRef(user);
  userRef.current = user;
  const changeUser = useCallback((next: User | null) => {
    authVersion.current++;
    setIsUnreachable(false);
    setIsLoading(false);
    setUser(next);
  }, []);

  useEffect(() => {
    // Any 401, of a read or a change, ends the login and what the device saved of it.
    setUnauthorizedHandler(() => {
      void syncWorker(null);
      changeUser(null);
    });
  }, [changeUser]);

  // Asked again when the connection is back after a read failed; with a user known the answer
  // only refreshes it (or ends the login on a 401). While nothing is known about the login (no
  // answer or an error answer, and no user) it is also asked again after a growing pause: a JSON
  // 500 leaves the connection looking fine, so no reconnect would ask.
  const { isOffline, connectionEpoch } = useOnline();
  const [retryAttempt, setRetryAttempt] = useState(0);
  useEffect(() => {
    if (!isUnreachable) {
      setRetryAttempt(0);
      return;
    }
    const timer = setTimeout(() => setRetryAttempt((attempt) => attempt + 1), retryDelayMs(retryAttempt));
    return () => clearTimeout(timer);
  }, [isUnreachable, retryAttempt]);
  useEffect(() => {
    if (isLogoutPending()) {
      // The last logout never reached the server; the session cookie may still be valid.
      setIsUnreachable(false);
      setIsLoading(false);
      return;
    }
    const version = ++authVersion.current;
    const isCurrent = () => authVersion.current === version && !isLogoutPending();
    api
      .get<User>("/me")
      .then((me) => {
        if (!isCurrent()) return;
        setUser(me);
        setIsUnreachable(false);
      })
      .catch((error) => {
        // The worker knows of a pending logout that this page lost (it could not store it). Its
        // refusal is taken up whether or not this answer is still current: the 401 that comes
        // with it has just invalidated this request.
        if (errorMessage(error) === LOGGING_OUT_ERROR && !isLogoutPending()) void setLogoutPending(true).then(finishPendingLogout);
        if (!isCurrent()) return;
        // Only a confirmed 401 ends the login. Any other failure, an error answer included, says
        // nothing about it: with a user known the page keeps working with it.
        const isUnauthorized = error instanceof ApiError && error.status === 401;
        setIsUnreachable(!isUnauthorized && !userRef.current);
        if (isUnauthorized) setUser(null);
      })
      .finally(() => isCurrent() && setIsLoading(false));
  }, [connectionEpoch, retryAttempt]);

  // The worker learns who is logged in, once /me has answered (before that nobody is known).
  const userId = user?.id ?? null;
  useEffect(() => {
    if (!isLoading) void syncWorker(userId);
  }, [isLoading, userId]);

  // A logout that could not reach the server (offline) is finished as soon as there is a connection.
  useEffect(() => {
    if (!isOffline && isLogoutPending()) void finishPendingLogout();
  }, [isOffline]);

  // Boards saved for offline reading that the user lost access to meanwhile are deleted as soon as
  // the app is online (the worker was told who is logged in by the effect above, which runs first).
  useEffect(() => {
    if (!isLoading && userId && !isOffline) void dropSavedBoardsWithoutAccess();
  }, [isLoading, userId, isOffline]);

  // Another tab logging out logs this one out at once.
  useEffect(() => onLogoutPendingChange((isPending) => isPending && changeUser(null)), [changeUser]);

  // The device is logged out and cleared first, and the logout is marked as pending before the
  // request goes out: a slow, failed or never sent request (offline) must neither delay it nor
  // lose it. The app stays logged out until the server has agreed.
  const logout = useCallback(async () => {
    // While the logout is pending nothing authenticated goes out, so this browser leaves push first.
    await leavePushForLogout();
    const isStored = await setLogoutPending(true);
    await syncWorker(null);
    changeUser(null);
    const ended = await Promise.race([
      api.post<LogoutAnswer | undefined>("/auth/logout").then((answer) => ({ answer })),
      new Promise<null>((resolve) => setTimeout(resolve, LOGOUT_TIMEOUT_MS, null)),
    ]).catch(() => null);
    if (ended) await setLogoutPending(false);
    else if (!isStored) setLogoutNotice(LOGOUT_NOTICE);
    // Only a logout the server confirmed signs out at the provider; a pending one (finishPendingLogout) does not.
    const providerUrl = providerLogoutUrl(ended?.answer);
    if (providerUrl) window.location.assign(providerUrl);
  }, [changeUser]);

  // The server ended the session and cleared the cookie, so there is nothing left to finish
  // later; the device only forgets what it saved, like after a 401.
  const signOutEverywhere = useCallback(
    async (unlinkProviders: boolean) => {
      await api.post("/me/sign-out-everywhere", { unlink_providers: unlinkProviders });
      void syncWorker(null);
      changeUser(null);
    },
    [changeUser],
  );

  const session = useMemo(() => ({ user, isLoading, isUnreachable, setUser: changeUser, logout, signOutEverywhere, logoutNotice, instanceColorTheme, setInstanceColorTheme, previewTheme, setPreviewTheme, setBoardColorTheme }), [user, isLoading, isUnreachable, changeUser, logout, signOutEverywhere, logoutNotice, instanceColorTheme, previewTheme]);
  return <SessionContext.Provider value={session}>{children}</SessionContext.Provider>;
}
