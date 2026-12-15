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
import { ProfileDialog } from "./ProfileDialog";
import { SearchBox } from "./SearchBox";

export function TopBar() {
  const { user, logout } = useSession();
  const location = useLocation();
  const navigate = useNavigate();
  const [isProfileOpen, setIsProfileOpen] = useState(false);
  const [isCreateBoardOpen, setIsCreateBoardOpen] = useState(false);
  const [isCreateTeamOpen, setIsCreateTeamOpen] = useState(false);
  const { isOffline, cachedAt } = useOnline();
  const savedAt = cachedAt ? ` Showing what was saved at ${cachedAt.toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" })}.` : "";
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
          <NotificationBell onOpenSettings={() => setIsProfileOpen(true)} />
          <Popover button={<Avatar name={user.name} color={user.avatar_color} url={user.avatar_url} />} buttonClassName="avatar-button" buttonTitle="Account" align="right" title={user.name}>
            {(close) => (
              <div className="menu">
                <div className="menu-note">{user.email}</div>
                <button
                  className="menu-item"
                  onClick={() => {
                    close();
                    setIsProfileOpen(true);
                  }}
                >
                  Profile and settings
                </button>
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
          {isProfileOpen && <ProfileDialog onClose={() => setIsProfileOpen(false)} />}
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
