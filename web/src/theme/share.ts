// Sharing a theme: the theme string, and a link that opens a preview of it. Both are user input
// when they come back, so they go through the strict parseTheme and nothing else.
import { parseTheme, themeString, usableTheme, type ThemeSpec } from "./engine";

const LINK_PARAMETER = "theme";

/** The link that shows a theme to whoever opens it; they still have to say "Apply". */
export function themeLink(spec: ThemeSpec): string {
  return `${window.location.origin}/?${LINK_PARAMETER}=${encodeURIComponent(themeString(spec))}`;
}

/** What "Copy theme" puts on the clipboard: the string, then the link. */
export function themeShareText(spec: ThemeSpec): string {
  return `${themeString(spec)}\n${themeLink(spec)}`;
}

/**
 * Finds the theme in pasted text: a theme string, or a link with ?theme= (an optional second
 * line, as "Copy theme" writes it, is ignored). Null unless it is a valid, readable theme.
 */
export function themeFromPastedText(text: string): ThemeSpec | null {
  const firstLine = text.trim().split(/\r?\n/)[0].trim();
  if (/^https?:\/\//i.test(firstLine)) {
    try {
      return usableTheme(parseTheme(new URL(firstLine).searchParams.get(LINK_PARAMETER) ?? ""));
    } catch {
      return null;
    }
  }
  return usableTheme(parseTheme(firstLine));
}

/** The theme a link in the address bar shares, if it is a valid and readable one. */
export function themeFromAddress(): ThemeSpec | null {
  const shared = new URL(window.location.href).searchParams.get(LINK_PARAMETER);
  return shared === null ? null : usableTheme(parseTheme(shared));
}

/** Removes ?theme= from the address bar, so that a reload does not ask again. */
export function forgetThemeInAddress() {
  const address = new URL(window.location.href);
  if (!address.searchParams.has(LINK_PARAMETER)) return;
  address.searchParams.delete(LINK_PARAMETER);
  window.history.replaceState(window.history.state, "", address.pathname + address.search + address.hash);
}
