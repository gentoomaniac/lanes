import { useState } from "react";
import { Link } from "react-router";
import { api, errorMessage } from "../api";
import { useSession } from "../session";
import type { User } from "../types";
import { themeString } from "./engine";
import { themeName } from "./ThemeSection";

/**
 * Shown while a theme from a shared link is previewed. The link never changes anything on its
 * own: the theme is only worn for a look until the person says "Apply" or "Dismiss".
 */
export function ThemeBanner() {
  const { user, setUser, previewTheme, setPreviewTheme } = useSession();
  const [error, setError] = useState("");
  if (!previewTheme) return null;

  const apply = async () => {
    setError("");
    try {
      setUser(await api.patch<User>("/me", { color_theme: themeString(previewTheme) }));
      setPreviewTheme(null);
    } catch (e) {
      setError(errorMessage(e));
    }
  };

  return (
    <div className="theme-banner" role="status">
      <span>
        Previewing the theme <strong>{themeName(previewTheme)}</strong> from a link.
        {!user && (
          <>
            {" "}
            <Link to="/login">Log in</Link> to keep it.
          </>
        )}
      </span>
      {user && (
        <button className="button primary" onClick={() => void apply()}>
          Apply
        </button>
      )}
      <button className="button" onClick={() => setPreviewTheme(null)}>
        Dismiss
      </button>
      {error && <span className="form-error">{error}</span>}
    </div>
  );
}
