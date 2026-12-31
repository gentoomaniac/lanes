import { Fragment, useEffect } from "react";
import { Navigate, Outlet, Route, Routes, useLocation } from "react-router";
import { BrowserNotifier } from "./browserNotifications/BrowserNotifier";
import { ChatDock } from "./chat/ChatDock";
import { OidcNotice } from "./components/OidcNotice";
import { RecoveryCodesNotice } from "./components/RecoveryCodesNotice";
import { loginReturnPath } from "./loginReturn";
import { TopBar } from "./components/TopBar";
import { BoardEntry, CardEntry, CardNumberEntry, CardRefEntry, ShortRefEntry } from "./board/RefRoutes";
import { OpenBoardProvider } from "./board/openBoard";
import { InboxCardModal } from "./board/card/CardModal";
import { BoardSettingsPage } from "./board/BoardSettingsPage";
import { AdminPage } from "./pages/AdminPage";
import { AuthPage } from "./pages/AuthPage";
import { CardsPage } from "./pages/CardsPage";
import { AuditLogTab } from "./pages/AuditLogTab";
import { BoardsTab } from "./pages/BoardsTab";
import { ForcedPasswordChange } from "./pages/ForcedPasswordChange";
import { ForgotPasswordPage, ResetPasswordPage } from "./pages/PasswordReset";
import { UnsubscribePage } from "./pages/UnsubscribePage";
import { GeneralTab } from "./pages/GeneralTab";
import { HomePage } from "./pages/HomePage";
import { ImportTrelloPage } from "./pages/ImportTrelloPage";
import { InboxPage } from "./pages/InboxPage";
import { LinkTypesTab } from "./pages/LinkTypesTab";
import { MailSettings } from "./pages/MailSettings";
import { OidcSettings } from "./pages/OidcSettings";
import { OverviewTab } from "./pages/OverviewTab";
import { ActivityPage } from "./pages/settings/ActivityPage";
import { ApplicationsPage } from "./pages/settings/ApplicationsPage";
import { NotificationsPage } from "./notifications/NotificationsPage";
import { PreferencesPage } from "./pages/settings/PreferencesPage";
import { ProfilePage } from "./pages/settings/ProfilePage";
import { SecurityPage } from "./pages/settings/SecurityPage";
import { StoragePage } from "./pages/settings/StoragePage";
import { SettingsLayout } from "./pages/settings/SettingsLayout";
import { rememberSettingsReturn } from "./pages/settings/returnPath";
import { ADMIN_PAGES } from "./pages/settings/sections";
import { TeamBoardsPage, TeamLayout, TeamMembersPage, TeamRedirect, TeamSettingsPage } from "./pages/settings/TeamPages";
import { TrelloConnectPage } from "./pages/TrelloConnectPage";
import { UsersTab } from "./pages/UsersTab";
import { useOnline } from "./online";
import { useSession } from "./session";
import { ThemeBanner } from "./theme/ThemeBanner";

/** Pages that need a login: logged-out visitors are sent to /login and back afterwards. */
function RequireLogin() {
  const { user, isLoading, isUnreachable } = useSession();
  const location = useLocation();
  if (isLoading) return <p className="page-message">Loading…</p>;
  if (isUnreachable) return <p className="page-message">The server can't be reached. This page loads when the connection is back.</p>;
  if (!user) return <Navigate to="/login" state={{ from: loginReturnPath(location) }} replace />;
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
    <OpenBoardProvider>
      <div className="app-layout">
        <div className="app-main">
          <TopBar />
          {user && <OidcNotice />}
          {user && <RecoveryCodesNotice />}
          {/* A new key starts the page over when the connection is back after a read failed. */}
          <Fragment key={connectionEpoch}>
            <Outlet />
          </Fragment>
        </div>
        {user && <ChatDock />}
        {user && <BrowserNotifier />}
      </div>
    </OpenBoardProvider>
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
        <Route path="/unsubscribe" element={<UnsubscribePage />} />
        <Route element={<AppShell />}>
          <Route path="/:shortRef" element={<ShortRefEntry />} />
          <Route
            path="/b/:boardId"
            element={
              <CardRefEntry>
                <BoardEntry />
              </CardRefEntry>
            }
          >
            <Route path="c/:cardId" element={<CardEntry />} />
            <Route path=":number" element={<CardNumberEntry />} />
            <Route path="settings/:page?" element={<BoardSettingsPage />} />
          </Route>
          <Route element={<RequireLogin />}>
            <Route path="/" element={<HomePage />} />
            <Route path="/cards" element={<CardsPage />} />
            <Route path="/inbox" element={<InboxPage />}>
              <Route path="c/:cardId" element={<InboxCardModal />} />
            </Route>
            <Route path="/t/:teamId" element={<TeamRedirect />} />
            <Route path="/settings" element={<SettingsLayout />}>
              <Route index element={<Navigate to="profile" replace />} />
              <Route path="profile" element={<ProfilePage />} />
              <Route path="storage" element={<StoragePage />} />
              <Route path="activity" element={<ActivityPage />} />
              <Route path="cards" element={<Navigate to="/cards" replace />} />
              <Route path="notifications" element={<NotificationsPage />} />
              <Route path="preferences" element={<PreferencesPage />} />
              <Route path="security" element={<SecurityPage />} />
              <Route path="applications" element={<ApplicationsPage />} />
              <Route path="teams/:teamId" element={<TeamLayout />}>
                <Route index element={<TeamRedirect />} />
                <Route path="boards" element={<TeamBoardsPage />} />
                <Route path="members" element={<TeamMembersPage />} />
                <Route path="settings" element={<TeamSettingsPage />} />
              </Route>
            </Route>
            <Route path="/admin" element={<AdminPage />}>
              <Route index element={<Navigate to={ADMIN_PAGES[0].slug} replace />} />
              <Route path="overview" element={<OverviewTab />} />
              <Route path="general" element={<GeneralTab />} />
              <Route path="email" element={<MailSettings />} />
              <Route path="sso" element={<OidcSettings />} />
              <Route path="users" element={<UsersTab />} />
              <Route path="boards" element={<BoardsTab />} />
              <Route path="link-types" element={<LinkTypesTab />} />
              <Route path="audit-log" element={<AuditLogTab />} />
            </Route>
            <Route path="/import/trello" element={<ImportTrelloPage />} />
            <Route path="/import/trello/connect" element={<TrelloConnectPage />} />
          </Route>
        </Route>
      </Routes>
    </>
  );
}
