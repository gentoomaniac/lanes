import { Navigate, Outlet, Route, Routes, useLocation } from "react-router";
import { BrowserNotifier } from "./browserNotifications/BrowserNotifier";
import { ChatDock } from "./chat/ChatDock";
import { OidcNotice } from "./components/OidcNotice";
import { TopBar } from "./components/TopBar";
import { BoardPage } from "./board/BoardPage";
import { CardModal } from "./board/card/CardModal";
import { AdminPage } from "./pages/AdminPage";
import { AuthPage } from "./pages/AuthPage";
import { ForcedPasswordChange } from "./pages/ForcedPasswordChange";
import { ForgotPasswordPage, ResetPasswordPage } from "./pages/PasswordReset";
import { HomePage } from "./pages/HomePage";
import { ImportTrelloPage } from "./pages/ImportTrelloPage";
import { TeamPage } from "./pages/TeamPage";
import { TrelloConnectPage } from "./pages/TrelloConnectPage";
import { useSession } from "./session";
import { ThemeBanner } from "./theme/ThemeBanner";

/** Pages that need a login: logged-out visitors are sent to /login and back afterwards. */
function RequireLogin() {
  const { user, isLoading } = useSession();
  const location = useLocation();
  if (isLoading) return <p className="page-message">Loading…</p>;
  if (!user) return <Navigate to="/login" state={{ from: location.pathname }} replace />;
  return <Outlet />;
}

/** The top bar and page, with the chat beside them for logged-in users. */
function AppShell() {
  const { user } = useSession();
  return (
    <div className="app-layout">
      <div className="app-main">
        <TopBar />
        {user && <OidcNotice />}
        <Outlet />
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
            <Route path="/t/:teamId" element={<TeamPage />} />
            <Route path="/admin" element={<AdminPage />} />
            <Route path="/import/trello" element={<ImportTrelloPage />} />
            <Route path="/import/trello/connect" element={<TrelloConnectPage />} />
          </Route>
        </Route>
      </Routes>
    </>
  );
}
