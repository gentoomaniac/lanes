import { useState } from "react";
import { contrast } from "./colors";
import { MIN_TEXT_CONTRAST, parseTheme, themeProblem, themeString, themeVariables, type CustomColors, type ThemeSpec } from "./engine";
import { PRESETS, findPreset } from "./presets";
import { themeFromPastedText, themeShareText } from "./share";
import { ThemePreview } from "./ThemePreview";
import type { User } from "../types";

const DEFAULT_CUSTOM: CustomColors = { primary: "#0c6982", topbar: "#0f3d4c", page: null };
const DEFAULT_PAGE_COLOR = "#f3f4f6";

/** Name for people: the preset's name, or "Custom theme". */
export function themeName(theme: ThemeSpec): string {
  return theme.kind === "preset" ? (findPreset(theme.id)?.name ?? theme.id) : "Custom theme";
}

function isDarkMode(user: User): boolean {
  return user.theme === "dark" || (user.theme === "system" && window.matchMedia("(prefers-color-scheme: dark)").matches);
}

/** Colour inputs for a custom theme, a miniature of the result and how readable it is. */
function CustomThemeEditor({ initial, isDark, onUse }: { initial: CustomColors; isDark: boolean; onUse: (theme: ThemeSpec) => void }) {
  const [custom, setCustom] = useState(initial);
  const draft: ThemeSpec = { kind: "custom", ...custom };
  const { variables, warnings } = themeVariables(draft, isDark);
  const problem = themeProblem(draft);
  const checks: [string, number][] = [
    ["Text on the page", contrast(variables["--text"], variables["--bg"])],
    ["Muted text on lists", contrast(variables["--text-muted"], variables["--list-bg"])],
    ["Links and buttons on the page", contrast(variables["--primary"], variables["--bg"])],
    ["Button text", contrast(variables["--primary-text"], variables["--primary"])],
    ["Top bar text", contrast(variables["--topbar-text"], variables["--topbar-bg"])],
  ];

  return (
    <>
      <div className="theme-custom">
        <div className="theme-custom-inputs">
          <label className="theme-color-input">
            Primary
            <input type="color" value={custom.primary} onChange={(e) => setCustom({ ...custom, primary: e.target.value })} />
          </label>
          <label className="theme-color-input">
            Top bar
            <input type="color" value={custom.topbar} onChange={(e) => setCustom({ ...custom, topbar: e.target.value })} />
          </label>
          <label className="theme-color-input">
            <span>
              <input type="checkbox" checked={custom.page !== null} onChange={(e) => setCustom({ ...custom, page: e.target.checked ? DEFAULT_PAGE_COLOR : null })} /> Page
            </span>
            <input type="color" value={custom.page ?? DEFAULT_PAGE_COLOR} disabled={custom.page === null} onChange={(e) => setCustom({ ...custom, page: e.target.value })} />
          </label>
        </div>
        <ThemePreview theme={draft} isDark={isDark} />
      </div>
      <ul className="theme-checks" aria-label="Contrast of the custom theme">
        {checks.map(([label, ratio]) => (
          <li key={label} className={ratio >= MIN_TEXT_CONTRAST ? "pass" : "fail"}>
            {label}: {ratio.toFixed(1)}:1
          </li>
        ))}
      </ul>
      {warnings.length > 0 && (
        <p className="hint" role="status">
          Some colours were adjusted to stay readable (WCAG AA): {warnings.join(" ")}
        </p>
      )}
      {problem && (
        <p className="form-error" role="alert">
          {problem}
        </p>
      )}
      <div className="row">
        <button className="button" disabled={problem !== null} onClick={() => onUse(draft)}>
          Use custom theme
        </button>
      </div>
    </>
  );
}

/** The colour theme part of the profile dialog: presets, a custom theme, sharing and reset. */
export function ThemeSection({ user, instanceTheme, save }: { user: User; instanceTheme: ThemeSpec; save: (colorTheme: string) => Promise<boolean> }) {
  const own = parseTheme(user.color_theme);
  const current = own ?? instanceTheme;
  const isDark = isDarkMode(user);
  const [pasted, setPasted] = useState("");
  const [message, setMessage] = useState("");

  const choose = async (spec: ThemeSpec) => {
    const problem = themeProblem(spec);
    if (problem) return setMessage(problem);
    setMessage("");
    await save(themeString(spec));
  };

  const usePasted = async () => {
    const spec = themeFromPastedText(pasted);
    if (!spec) return setMessage("That is not a theme, or its colours cannot be made readable. Paste a theme string such as #5c5878,#ffffff, a preset name or a theme link.");
    setPasted("");
    await choose(spec);
  };

  const copy = async () => {
    try {
      await navigator.clipboard.writeText(themeShareText(current));
      setMessage("Copied the theme and a link to it.");
    } catch {
      setMessage("Copying is not allowed here. Select the theme string and copy it by hand.");
    }
  };

  const resetToInstance = () => {
    setMessage("");
    void save("");
  };

  return (
    <fieldset className="theme-section">
      <legend>Colour theme</legend>
      <p className="hint">{own ? `Your theme: ${themeName(own)}.` : `You use the instance's theme: ${themeName(instanceTheme)}.`} Board backgrounds are not changed by it.</p>
      <div className="theme-presets" role="radiogroup" aria-label="Colour theme">
        {PRESETS.map((preset) => {
          const spec: ThemeSpec = { kind: "preset", id: preset.id };
          const isSelected = current.kind === "preset" && current.id === preset.id;
          return (
            <button key={preset.id} role="radio" aria-checked={isSelected} className={`theme-tile ${isSelected ? "selected" : ""}`} title={preset.description} onClick={() => void choose(spec)}>
              <ThemePreview theme={spec} isDark={isDark} />
              <span className="theme-tile-name">{preset.name}</span>
            </button>
          );
        })}
      </div>

      <h3>Custom theme</h3>
      <CustomThemeEditor initial={current.kind === "custom" ? current : DEFAULT_CUSTOM} isDark={isDark} onUse={(spec) => void choose(spec)} />

      <h3>Share</h3>
      <div className="row">
        <input className="theme-string" readOnly aria-label="Theme string" value={themeString(current)} onFocus={(e) => e.target.select()} />
        <button className="button" onClick={() => void copy()}>
          Copy theme
        </button>
      </div>
      <div className="row">
        <input className="theme-string" aria-label="Paste a theme" placeholder="Paste a theme string or link" value={pasted} onChange={(e) => setPasted(e.target.value)} />
        <button className="button" disabled={pasted.trim() === ""} onClick={() => void usePasted()}>
          Use pasted theme
        </button>
      </div>
      {message && (
        <p className="hint" role="status">
          {message}
        </p>
      )}
      <div className="row">
        <button className="button" disabled={own === null} onClick={resetToInstance}>
          Reset to the instance theme
        </button>
      </div>
    </fieldset>
  );
}
