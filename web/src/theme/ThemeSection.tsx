import { parseTheme, themeString, type ThemeSpec } from "./engine";
import { PRESETS, findPreset } from "./presets";
import { ThemePreview } from "./ThemePreview";
import type { User } from "../types";

/** Name for people: the preset's name, or "Custom theme". */
export function themeName(theme: ThemeSpec): string {
  return theme.kind === "preset" ? (findPreset(theme.id)?.name ?? theme.id) : "Custom theme";
}

function isDarkMode(user: User): boolean {
  return user.theme === "dark" || (user.theme === "system" && window.matchMedia("(prefers-color-scheme: dark)").matches);
}

/** The colour theme part of the profile dialog: the presets and a way back to the default. */
export function ThemeSection({ user, instanceTheme, save }: { user: User; instanceTheme: ThemeSpec; save: (colorTheme: string) => Promise<boolean> }) {
  const own = parseTheme(user.color_theme);
  const current = own ?? instanceTheme;
  const isDark = isDarkMode(user);

  return (
    <fieldset className="theme-section">
      <legend>Colour theme</legend>
      <p className="hint">{own ? `Your theme: ${themeName(own)}.` : `You use the default theme: ${themeName(instanceTheme)}.`} Board backgrounds are not changed by it.</p>
      <div className="theme-presets" role="radiogroup" aria-label="Colour theme">
        {PRESETS.map((preset) => {
          const spec: ThemeSpec = { kind: "preset", id: preset.id };
          const isSelected = current.kind === "preset" && current.id === preset.id;
          return (
            <button key={preset.id} role="radio" aria-checked={isSelected} className={`theme-tile ${isSelected ? "selected" : ""}`} title={preset.description} onClick={() => void save(themeString(spec))}>
              <ThemePreview theme={spec} isDark={isDark} />
              <span className="theme-tile-name">{preset.name}</span>
            </button>
          );
        })}
      </div>
      <div className="row">
        <button className="button" disabled={own === null} onClick={() => void save("")}>
          Use the default theme
        </button>
      </div>
    </fieldset>
  );
}
