import { useState } from "react";
import { Link, useLocation, useNavigate } from "react-router";
import { useOnline } from "../online";
import { useSession } from "../session";
import { Avatar } from "./Avatar";
import { Logo } from "./Logo";
import { NotificationBell } from "../notifications/NotificationBell";
import { CreateBoardDialog } from "./CreateBoardDialog";
import { CreateTeamDialog } from "./CreateTeamDialog";
import { Popover } from "./Popover";
import { PREFERENCES_PATH, PROFILE_PATH } from "../pages/settings/sections";
import { SearchBox } from "./SearchBox";

export function TopBar() {
  const { user, logout } = useSession();
  const location = useLocation();
  const navigate = useNavigate();
  const [isCreateBoardOpen, setIsCreateBoardOpen] = useState(false);
  const [isCreateTeamOpen, setIsCreateTeamOpen] = useState(false);
  const { isOffline, cachedAt } = useOnline();
  const savedAt = cachedAt ? ` Showing what was saved at ${cachedAt.toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" })}.` : "";
  const inboxCount = user?.inbox_count ?? 0;
  const offlineTitle = `Offline.${savedAt} Changes are off until you're back online.`;

  return (
    <header className="topbar">
      <Link to="/" className="topbar-logo" aria-label="Lanes home">
        <Logo />
      </Link>
      {isOffline && (
        <span className="connection-pill" role="status" title={offlineTitle}>
          Offline
        </span>
      )}
      {user ? (
        <>
          <Link to="/" className="topbar-link">
            Boards
          </Link>
          <Link to="/cards" className="topbar-link wide-only">
            Cards
          </Link>
          <Link to="/inbox" className="topbar-link wide-only">
            Inbox
            {inboxCount > 0 && (
              <>
                <span className="topbar-badge" aria-hidden="true">
                  {inboxCount}
                </span>
                <span className="visually-hidden">, {inboxCount} cards</span>
              </>
            )}
          </Link>
          {!isOffline && (
            <Popover button="Create" buttonClassName="button primary" title="Create">
              {(close) => (
                <div className="menu">
                  <button
                    className="menu-item"
                    onClick={() => {
                      close();
                      setIsCreateBoardOpen(true);
                    }}
                  >
                    Create board
                  </button>
                  <button
                    className="menu-item"
                    onClick={() => {
                      close();
                      setIsCreateTeamOpen(true);
                    }}
                  >
                    Create team
                  </button>
                  <Link className="menu-item" to="/import/trello" onClick={close}>
                    Import from Trello
                  </Link>
                </div>
              )}
            </Popover>
          )}
          <span className="spacer" />
          <SearchBox />
          <NotificationBell onOpenSettings={() => navigate(PREFERENCES_PATH)} />
          <Popover button={<Avatar name={user.name} color={user.avatar_color} url={user.avatar_url} />} buttonClassName="avatar-button" buttonTitle="Account" align="right" title={user.name}>
            {(close) => (
              <div className="menu">
                <div className="menu-note">{user.email}</div>
                <Link className="menu-item phone-only" to="/cards" onClick={close}>
                  Cards
                </Link>
                <Link className="menu-item phone-only" to="/inbox" onClick={close}>
                  Inbox{inboxCount > 0 && ` (${inboxCount})`}
                </Link>
                <Link className="menu-item" to={PROFILE_PATH} onClick={close}>
                  Profile and settings
                </Link>
                {user.is_admin && (
                  <button
                    className="menu-item"
                    onClick={() => {
                      close();
                      navigate("/admin");
                    }}
                  >
                    Server settings
                  </button>
                )}
                <button className="menu-item" onClick={() => void logout()}>
                  Log out
                </button>
              </div>
            )}
          </Popover>
          {isCreateBoardOpen && <CreateBoardDialog initialTeamId={null} onClose={() => setIsCreateBoardOpen(false)} />}
          {isCreateTeamOpen && <CreateTeamDialog onClose={() => setIsCreateTeamOpen(false)} />}
        </>
      ) : (
        <>
          <span className="spacer" />
          <Link to="/login" state={{ from: location.pathname }} className="button primary">
            Log in
          </Link>
        </>
      )}
    </header>
  );
}
