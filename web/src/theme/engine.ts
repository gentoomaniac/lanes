// The theme engine: turns a theme (a preset id or three colours) into CSS variables, guards the
// contrast, and applies the result to <html> at runtime. A theme string is user input (pasted,
// shared in a link, stored on the server), so parseTheme is strict.
import { BLACK, WHITE, contrast, ensureContrast, fromHsl, isHexColor, luminance, mix, readableOn, toHsl } from "./colors.ts";
import { DEFAULT_PRESET_ID, findPreset, type Palette } from "./presets.ts";

export const MIN_TEXT_CONTRAST = 4.5;
const MIN_FOCUS_CONTRAST = 3;

/** Colours of a custom theme: primary, top bar and (optional) page background, all #rrggbb. */
export interface CustomColors {
  primary: string;
  topbar: string;
  page: string | null;
}

export type ThemeSpec = { kind: "preset"; id: string } | ({ kind: "custom" } & CustomColors);

export const DEFAULT_THEME: ThemeSpec = { kind: "preset", id: DEFAULT_PRESET_ID };

// The page colour a custom theme gets when it names none: the brand's cool gray.
const DEFAULT_PAGE_LIGHT = "#f3f4f6";

const MAX_THEME_STRING_LENGTH = 40;

/**
 * Reads a theme string: a preset id ("ollert") or "#primary,#topbar" or "#primary,#topbar,#page",
 * each colour exactly six hex digits. Anything else is rejected (null); case is ignored.
 */
export function parseTheme(input: string): ThemeSpec | null {
  const text = input.trim().toLowerCase();
  if (text.length === 0 || text.length > MAX_THEME_STRING_LENGTH) return null;
  if (findPreset(text)) return { kind: "preset", id: text };
  const colors = text.split(",");
  if (colors.length < 2 || colors.length > 3 || !colors.every(isHexColor)) return null;
  return { kind: "custom", primary: colors[0], topbar: colors[1], page: colors[2] ?? null };
}

/** The canonical string of a theme, as it is stored, copied and put in links. */
export function themeString(spec: ThemeSpec): string {
  if (spec.kind === "preset") return spec.id;
  return [spec.primary, spec.topbar, ...(spec.page ? [spec.page] : [])].join(",");
}

/** A custom theme's palettes: dark values are derived from the same three colours. */
export function customPalettes({ primary, topbar, page }: CustomColors): { light: Palette; dark: Palette } {
  const pageLight = page ?? DEFAULT_PAGE_LIGHT;
  const [pageHue, pageSaturation] = toHsl(pageLight);
  const [primaryHue, primarySaturation, primaryLightness] = toHsl(primary);
  const [topbarHue, topbarSaturation, topbarLightness] = toHsl(topbar);

  const lightText = readableOn(pageLight, "#1c1e26", WHITE);
  // Dialogs and cards move away from the text colour, which only raises the contrast.
  const lightSurface = readableOn(pageLight) === BLACK ? mix(pageLight, WHITE, 0.7) : mix(pageLight, BLACK, 0.1);
  const light: Palette = {
    primary,
    primaryHover: mix(primary, BLACK, 0.18),
    topbar,
    topbarText: readableOn(topbar),
    bg: pageLight,
    surface: lightSurface,
    text: lightText,
    muted: mix(lightText, pageLight, 0.35),
    border: mix(pageLight, lightText, 0.15),
    focus: primary,
  };

  const darkBg = fromHsl(pageHue, Math.min(pageSaturation, 0.2), 0.09);
  const darkText = "#e6e7eb";
  const dark: Palette = {
    primary: fromHsl(primaryHue, Math.min(primarySaturation, 0.85), Math.max(primaryLightness, 0.72)),
    primaryHover: "",
    topbar: fromHsl(topbarHue, topbarSaturation, Math.min(topbarLightness, 0.2)),
    topbarText: "",
    bg: darkBg,
    surface: mix(darkBg, WHITE, 0.06),
    text: darkText,
    muted: mix(darkText, darkBg, 0.35),
    border: mix(darkBg, darkText, 0.18),
    focus: "",
  };
  dark.primaryHover = mix(dark.primary, WHITE, 0.2);
  dark.topbarText = readableOn(dark.topbar);
  dark.focus = dark.primaryHover;
  return { light, dark };
}

export function palettesOf(spec: ThemeSpec): { light: Palette; dark: Palette } {
  if (spec.kind === "custom") return customPalettes(spec);
  const preset = findPreset(spec.id) ?? findPreset(DEFAULT_PRESET_ID)!;
  return { light: preset.light, dark: preset.dark };
}

/** The colours a theme paints, derived from its palette; text has to be readable on all of them. */
export interface Surfaces {
  bg: string;
  surface: string;
  list: string;
  card: string;
  sunken: string;
  disabled: string;
  hover: string;
  /** Buttons are translucent: these are the page and the dialog with a hovered button on them. */
  buttonOnPage: string;
  buttonOnSurface: string;
}

/** The colour that lists, hovers and buttons are tinted with: the text colour, or its opposite. */
function tintOf(palette: Palette, isFlipped: boolean): string {
  if (!isFlipped) return palette.text;
  return contrast(BLACK, palette.text) > contrast(WHITE, palette.text) ? BLACK : WHITE;
}

function surfacesOf(palette: Palette, isDark: boolean, isFlipped: boolean): Surfaces {
  const { bg, surface } = palette;
  const tint = tintOf(palette, isFlipped);
  return {
    bg,
    surface,
    list: isDark ? mix(bg, BLACK, 0.45) : mix(bg, tint, 0.04),
    card: isDark ? mix(surface, tint, 0.03) : surface,
    sunken: isDark ? bg : mix(bg, tint, 0.1),
    disabled: mix(bg, tint, 0.1),
    hover: mix(surface, tint, 0.06),
    buttonOnPage: mix(bg, tint, isDark ? 0.18 : 0.14),
    buttonOnSurface: mix(surface, tint, isDark ? 0.18 : 0.14),
  };
}

// Status colours keep their meaning (red, green) in every theme; only their lightness follows it.
const STATUS_COLORS = {
  light: { danger: "#b92d26", success: "#17714b" },
  dark: { danger: "#f87168", success: "#4bce97" },
};

export interface GuardedPalette {
  palette: Palette;
  surfaces: Surfaces;
  isFlipped: boolean;
  danger: string;
  success: string;
  /** What had to be changed to keep text and buttons at WCAG AA, in words for the person editing. */
  warnings: string[];
  /** What cannot be fixed: a theme with problems is refused, never applied. */
  problems: string[];
}

/**
 * Never lets a palette make text unreadable. Text falls back to the stored colour, near black or
 * white and finally pure black or white; if even that fails on the tinted surfaces they are tinted
 * the other way, away from the text. Muted text, the primary colour, the focus ring and the status
 * colours are then moved toward the text's side until they pass on every surface they sit on.
 */
export function guardPalette(input: Palette, isDark: boolean): GuardedPalette {
  const palette = { ...input };
  const warnings: string[] = [];
  const mode = isDark ? "dark" : "light";
  const allSurfaces = (isFlipped: boolean) => Object.values(surfacesOf(palette, isDark, isFlipped));
  const isReadable = (isFlipped: boolean) => allSurfaces(isFlipped).every((background) => contrast(palette.text, background) >= MIN_TEXT_CONTRAST);

  let isFlipped = false;
  const textCandidates = [input.text, isDark ? "#f4f5f7" : "#101114", isDark ? WHITE : BLACK, BLACK, WHITE];
  search: for (const flipped of [false, true]) {
    for (const candidate of textCandidates) {
      palette.text = candidate;
      if (isReadable(flipped)) {
        isFlipped = flipped;
        break search;
      }
    }
  }
  const problems: string[] = [];
  if (!isReadable(isFlipped)) problems.push(`No text colour is readable on the ${mode} page of this theme.`);
  if (palette.text !== input.text) warnings.push(`Text colour replaced to stay readable in ${mode} mode.`);
  if (isFlipped) warnings.push(`Lists and cards are tinted the other way to keep text readable in ${mode} mode.`);

  const surfaces = surfacesOf(palette, isDark, isFlipped);
  // Translucent buttons only carry the text colour; everything else sits on these.
  const backgrounds = [surfaces.bg, surfaces.surface, surfaces.list, surfaces.card, surfaces.sunken, surfaces.disabled, surfaces.hover];
  // Everything else moves away from the surfaces, to the side of the text.
  const towardLight = luminance(palette.text) > luminance(palette.bg);
  const reach = (color: string, minimum: number) => {
    let reached = color;
    for (const background of backgrounds) {
      const result = ensureContrast(reached, background, minimum, towardLight);
      reached = result.color;
    }
    return reached;
  };

  const muted = reach(palette.muted, MIN_TEXT_CONTRAST);
  if (muted !== palette.muted) warnings.push(`Muted text adjusted to stay readable in ${mode} mode.`);
  palette.muted = muted;

  const primary = reach(palette.primary, MIN_TEXT_CONTRAST);
  if (primary !== palette.primary) {
    warnings.push(`Primary colour ${towardLight ? "lightened" : "darkened"} so that links and buttons are readable in ${mode} mode.`);
    palette.primary = primary;
    palette.primaryHover = mix(primary, towardLight ? WHITE : BLACK, 0.18);
  }
  if (backgrounds.some((background) => contrast(palette.focus, background) < MIN_FOCUS_CONTRAST)) palette.focus = palette.primary;
  if (contrast(palette.topbarText, palette.topbar) < MIN_TEXT_CONTRAST) palette.topbarText = readableOn(palette.topbar);

  const status = STATUS_COLORS[mode];
  return { palette, surfaces, isFlipped, danger: reach(status.danger, MIN_TEXT_CONTRAST), success: reach(status.success, MIN_TEXT_CONTRAST), warnings, problems };
}

function rgba(hex: string, alpha: number): string {
  const value = parseInt(hex.slice(1), 16);
  return `rgba(${(value >> 16) & 255}, ${(value >> 8) & 255}, ${value & 255}, ${alpha})`;
}

/** The CSS custom properties of a guarded palette: the chosen ones and those derived from them. */
export function cssVariables(guarded: GuardedPalette, isDark: boolean): Record<string, string> {
  const { palette, surfaces } = guarded;
  const { primary, topbar } = palette;
  const tint = tintOf(palette, guarded.isFlipped);
  // On a top bar close to the primary colour the primary would vanish: use the bar's own text.
  const topbarAccent = contrast(primary, topbar) >= MIN_FOCUS_CONTRAST ? primary : palette.topbarText;
  const topbarAction = topbarAccent === primary ? primary : mix(topbar, palette.topbarText, 0.22);
  return {
    "--bg": surfaces.bg,
    "--surface": surfaces.surface,
    "--surface-hover": surfaces.hover,
    "--surface-sunken": surfaces.sunken,
    "--button-bg": rgba(tint, isDark ? 0.1 : 0.07),
    "--button-hover": rgba(tint, isDark ? 0.18 : 0.14),
    "--text": palette.text,
    "--text-muted": palette.muted,
    "--border": palette.border,
    "--primary": primary,
    "--primary-hover": palette.primaryHover,
    "--primary-text": readableOn(primary, "#101114", WHITE),
    "--focus": palette.focus,
    "--danger": guarded.danger,
    "--success": guarded.success,
    "--list-bg": surfaces.list,
    "--card-bg": surfaces.card,
    "--topbar-bg": topbar,
    "--topbar-text": palette.topbarText,
    "--topbar-accent": topbarAccent,
    "--topbar-action-bg": topbarAction,
    "--topbar-action-text": readableOn(topbarAction, "#101114", WHITE),
    "--disabled-bg": surfaces.disabled,
    "--disabled-text": palette.muted,
  };
}

/** Pairs of variables that must stay readable: [foreground, background, minimum contrast]. */
function readablePairs(): [string, string, number][] {
  const onSurfaces = ["--bg", "--surface", "--list-bg", "--card-bg", "--surface-sunken", "--disabled-bg", "--surface-hover"];
  const pairs: [string, string, number][] = [];
  for (const background of onSurfaces) {
    for (const foreground of ["--text", "--text-muted", "--primary", "--danger", "--success"]) pairs.push([foreground, background, MIN_TEXT_CONTRAST]);
    pairs.push(["--focus", background, MIN_FOCUS_CONTRAST]);
  }
  pairs.push(["--primary-text", "--primary", MIN_TEXT_CONTRAST], ["--topbar-text", "--topbar-bg", MIN_TEXT_CONTRAST], ["--topbar-action-text", "--topbar-action-bg", MIN_TEXT_CONTRAST]);
  return pairs;
}

/**
 * Checks resolved variables against WCAG AA (4.5:1 for text, 3:1 for the focus ring) and names
 * every pair that fails. It looks only at the result, so it also checks the guard itself.
 */
export function readabilityProblems(variables: Record<string, string>): string[] {
  return readablePairs()
    .filter(([foreground, background, minimum]) => contrast(variables[foreground], variables[background]) < minimum)
    .map(([foreground, background]) => `${foreground} on ${background}`);
}

export interface ResolvedTheme {
  /** CSS variables per mode; empty for the default theme, whose values are in styles.css. */
  light: Record<string, string>;
  dark: Record<string, string>;
  warnings: string[];
}

/** All CSS variables of a theme in one mode, with what the guard changed and what it could not fix. */
export function themeVariables(spec: ThemeSpec, isDark: boolean): { variables: Record<string, string>; warnings: string[]; problems: string[] } {
  const palettes = palettesOf(spec);
  const guarded = guardPalette(isDark ? palettes.dark : palettes.light, isDark);
  const variables = cssVariables(guarded, isDark);
  const unreadable = readabilityProblems(variables).map((pair) => `${isDark ? "Dark" : "Light"} mode: ${pair} is below AA.`);
  return { variables, warnings: guarded.warnings, problems: [...guarded.problems, ...unreadable] };
}

/** Why a theme cannot be used (its colours cannot be made readable), or null. Such a theme is never applied. */
export function themeProblem(spec: ThemeSpec): string | null {
  const problems = [themeVariables(spec, false), themeVariables(spec, true)].flatMap((mode) => mode.problems);
  return problems.length > 0 ? `These colours cannot be made readable (WCAG AA). ${problems[0]}` : null;
}

/** The theme if it can be worn, null for no theme or one whose colours cannot be made readable. */
export function usableTheme(spec: ThemeSpec | null): ThemeSpec | null {
  return spec !== null && themeProblem(spec) === null ? spec : null;
}

export function resolveTheme(spec: ThemeSpec): ResolvedTheme {
  if (spec.kind === "preset" && spec.id === DEFAULT_PRESET_ID) return { light: {}, dark: {}, warnings: [] };
  const light = themeVariables(spec, false);
  const dark = themeVariables(spec, true);
  return { light: light.variables, dark: dark.variables, warnings: [...light.warnings, ...dark.warnings] };
}

// What the paint script (public/theme-paint.js) reads before the app has loaded.
const PAINT_KEY = "lanes.paint";
const MANAGED_VARIABLES = Object.keys(themeVariables(DEFAULT_THEME, false).variables);

// index.html has one theme-color meta per colour scheme (what the browser and the installed app
// paint around the page); their colours are the default theme's top bar.
const themeColorDefaults = new Map<HTMLMetaElement, string>();

/** Paints the browser's theme colour like the top bar, in the mode the app is in (not the system's). */
function updateThemeColor(variables: Record<string, string>, isDark: boolean) {
  for (const meta of document.querySelectorAll<HTMLMetaElement>('meta[name="theme-color"]')) {
    if (!themeColorDefaults.has(meta)) themeColorDefaults.set(meta, meta.content);
  }
  const defaultOfMode = [...themeColorDefaults].find(([meta]) => meta.media.includes("dark") === isDark)?.[1];
  for (const meta of themeColorDefaults.keys()) meta.content = variables["--topbar-bg"] ?? defaultOfMode ?? meta.content;
}

/**
 * Sets the theme's variables on <html> for the mode in use, replacing the previous theme's.
 * `remembered` is the theme the next first paint wears: the user's own, which differs from the
 * shown one while a board's theme is on.
 */
export function applyResolvedTheme(resolved: ResolvedTheme, isDark: boolean, mode: string, remembered: ResolvedTheme = resolved) {
  const style = document.documentElement.style;
  const variables = isDark ? resolved.dark : resolved.light;
  for (const name of MANAGED_VARIABLES) style.removeProperty(name);
  for (const [name, value] of Object.entries(variables)) style.setProperty(name, value);
  updateThemeColor(variables, isDark);
  document.documentElement.dataset.theme = isDark ? "dark" : "light";
  try {
    localStorage.setItem(PAINT_KEY, JSON.stringify({ mode, light: remembered.light, dark: remembered.dark }));
  } catch {
    // The copy only prevents a flash on the next first paint; the server has the theme.
  }
}
