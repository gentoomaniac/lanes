import { DEFAULT_THEME, parseTheme, usableTheme, type ThemeSpec } from "./engine.ts";

export interface ThemeChoices {
  /** A theme shown for a look (a shared link) that is not saved. */
  previewTheme: ThemeSpec | null;
  /** The theme of the open board, "" while no board is open or it has none. */
  boardColorTheme: string;
  /** The user's switch "Use board themes". */
  useBoardThemes: boolean;
  /** The user's own theme, "" for none. */
  ownColorTheme: string;
  /** The instance's default theme, "" for the built-in one. */
  instanceColorTheme: string;
}

/**
 * The theme in use: a preview, else the open board's (for people who use board themes), else the
 * user's own, else the instance's, else the built-in one. A theme whose colours cannot be made
 * readable is skipped.
 */
export function themeToShow({ previewTheme, boardColorTheme, useBoardThemes, ownColorTheme, instanceColorTheme }: ThemeChoices): ThemeSpec {
  const board = useBoardThemes ? usableTheme(parseTheme(boardColorTheme)) : null;
  return previewTheme ?? board ?? usableTheme(parseTheme(ownColorTheme)) ?? usableTheme(parseTheme(instanceColorTheme)) ?? DEFAULT_THEME;
}
