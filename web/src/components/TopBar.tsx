import { useState } from "react";
import { Link, useLocation } from "react-router";
import { useSession } from "../session";
import { Avatar } from "./Avatar";
import { Logo } from "./Logo";
import { Popover } from "./Popover";
import { ProfileDialog } from "./ProfileDialog";

export function TopBar() {
  const { user, logout } = useSession();
  const location = useLocation();
  const [isProfileOpen, setIsProfileOpen] = useState(false);

  return (
    <header className="topbar">
      <Link to="/" className="topbar-logo" aria-label="Lanes home">
        <Logo />
      </Link>
      {user ? (
        <>
          <Link to="/" className="topbar-link">
            Boards
          </Link>
          <span className="spacer" />
          <Popover button={<Avatar name={user.name} color={user.avatar_color} />} buttonClassName="avatar-button" buttonTitle="Account" align="right" title={user.name}>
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
                <button className="menu-item" onClick={() => void logout()}>
                  Log out
                </button>
              </div>
            )}
          </Popover>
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
