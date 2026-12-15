import type { CSSProperties } from "react";
import { themeVariables, type ThemeSpec } from "./engine";

/**
 * A miniature of the app in a theme: top bar, a list with cards, a primary button. It paints
 * itself with the theme's own variables, so it shows exactly what the theme will look like.
 */
export function ThemePreview({ theme, isDark }: { theme: ThemeSpec; isDark: boolean }) {
  const { variables } = themeVariables(theme, isDark);
  return (
    <div className="theme-preview" style={variables as CSSProperties} aria-hidden="true">
      <div className="theme-preview-bar">
        <span className="theme-preview-logo" />
        <span className="theme-preview-link" />
        <span className="theme-preview-action" />
      </div>
      <div className="theme-preview-page">
        <div className="theme-preview-list">
          <span className="theme-preview-title" />
          <span className="theme-preview-card" />
          <span className="theme-preview-card short" />
        </div>
        <div className="theme-preview-list">
          <span className="theme-preview-title" />
          <span className="theme-preview-card" />
          <span className="theme-preview-button" />
        </div>
      </div>
    </div>
  );
}
