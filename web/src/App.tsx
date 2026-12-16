import { Fragment, useEffect } from "react";
import { Navigate, Outlet, Route, Routes, useLocation } from "react-router";
import { BrowserNotifier } from "./browserNotifications/BrowserNotifier";
import { ChatDock } from "./chat/ChatDock";
import { OidcNotice } from "./components/OidcNotice";
import { TopBar } from "./components/TopBar";
import { BoardPage } from "./board/BoardPage";
import { CardModal } from "./board/card/CardModal";
import { AdminPage } from "./pages/AdminPage";
import { AuthPage } from "./pages/AuthPage";
import { CardsPage } from "./pages/CardsPage";
import { ForcedPasswordChange } from "./pages/ForcedPasswordChange";
import { ForgotPasswordPage, ResetPasswordPage } from "./pages/PasswordReset";
import { HomePage } from "./pages/HomePage";
import { ImportTrelloPage } from "./pages/ImportTrelloPage";
import { ActivityPage } from "./pages/settings/ActivityPage";
import { ApplicationsPage } from "./pages/settings/ApplicationsPage";
import { NotificationsPage } from "./notifications/NotificationsPage";
import { PreferencesPage } from "./pages/settings/PreferencesPage";
import { ProfilePage } from "./pages/settings/ProfilePage";
import { SettingsLayout } from "./pages/settings/SettingsLayout";
import { rememberSettingsReturn } from "./pages/settings/returnPath";
import { TeamBoardsPage, TeamLayout, TeamMembersPage, TeamRedirect, TeamSettingsPage } from "./pages/settings/TeamPages";
import { TrelloConnectPage } from "./pages/TrelloConnectPage";
import { useOnline } from "./online";
import { useSession } from "./session";
import { ThemeBanner } from "./theme/ThemeBanner";

/** Pages that need a login: logged-out visitors are sent to /login and back afterwards. */
function RequireLogin() {
  const { user, isLoading, isUnreachable } = useSession();
  const location = useLocation();
  if (isLoading) return <p className="page-message">Loading…</p>;
  if (isUnreachable) return <p className="page-message">The server can't be reached. This page loads when the connection is back.</p>;
  if (!user) return <Navigate to="/login" state={{ from: location.pathname }} replace />;
  return <Outlet />;
}

/** The top bar and page, with the chat beside them for logged-in users. */
function AppShell() {
  const { user } = useSession();
  const { connectionEpoch } = useOnline();
  const location = useLocation();
  // The settings pages' close button goes back to the last page outside them; an effect, because a
  // render may run twice or be thrown away.
  useEffect(() => {
    rememberSettingsReturn(location.pathname);
  }, [location.pathname]);
  return (
    <div className="app-layout">
      <div className="app-main">
        <TopBar />
        {user && <OidcNotice />}
        {/* A new key starts the page over when the connection is back after a read failed. */}
        <Fragment key={connectionEpoch}>
          <Outlet />
        </Fragment>
      </div>
      {user && <ChatDock />}
      {user && <BrowserNotifier />}
    </div>
  );
}

export function App() {
  const { user } = useSession();
  if (user?.must_change_password) return <ForcedPasswordChange />;
  return (
    <>
      <ThemeBanner />
      <Routes>
        <Route path="/login" element={<AuthPage mode="login" />} />
        <Route path="/register" element={<AuthPage mode="register" />} />
        <Route path="/forgot-password" element={<ForgotPasswordPage />} />
        <Route path="/reset-password" element={<ResetPasswordPage />} />
        <Route element={<AppShell />}>
          <Route path="/b/:boardId" element={<BoardPage />}>
            <Route path="c/:cardId" element={<CardModal />} />
          </Route>
          <Route element={<RequireLogin />}>
            <Route path="/" element={<HomePage />} />
            <Route path="/cards" element={<CardsPage />} />
            <Route path="/t/:teamId" element={<TeamRedirect />} />
            <Route path="/settings" element={<SettingsLayout />}>
              <Route index element={<Navigate to="profile" replace />} />
              <Route path="profile" element={<ProfilePage />} />
              <Route path="activity" element={<ActivityPage />} />
              <Route path="cards" element={<Navigate to="/cards" replace />} />
              <Route path="notifications" element={<NotificationsPage />} />
              <Route path="preferences" element={<PreferencesPage />} />
              <Route path="applications" element={<ApplicationsPage />} />
              <Route path="teams/:teamId" element={<TeamLayout />}>
                <Route index element={<TeamRedirect />} />
                <Route path="boards" element={<TeamBoardsPage />} />
                <Route path="members" element={<TeamMembersPage />} />
                <Route path="settings" element={<TeamSettingsPage />} />
              </Route>
            </Route>
            <Route path="/admin" element={<AdminPage />} />
            <Route path="/import/trello" element={<ImportTrelloPage />} />
            <Route path="/import/trello/connect" element={<TrelloConnectPage />} />
          </Route>
        </Route>
      </Routes>
    </>
  );
}
