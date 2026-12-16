// Where the settings pages' close button leads: the last page outside /settings worth going back
// to. Kept in sessionStorage so it survives a reload of a settings page; without it the board list.
const KEY = "lanes:settings-return";
let lastOutsidePath: string | null = null;

// Only pages that are safe and useful to reopen. Others are left out on purpose: /t/<id> only
// redirects into the team's settings, and the Trello connect page carries its token in the hash
// and would connect again. The path alone is kept, never the query or hash.
const RETURNABLE = [/^\/$/, /^\/b\/[^/]+(\/c\/[^/]+)?$/, /^\/cards$/, /^\/admin$/, /^\/import\/trello$/];

/** Remembers the current page if the close button may lead back to it. */
export function rememberSettingsReturn(pathname: string) {
  if (!RETURNABLE.some((pattern) => pattern.test(pathname))) return;
  lastOutsidePath = pathname;
  try {
    sessionStorage.setItem(KEY, pathname);
  } catch {
    // Storage may be off; the in-memory value still covers this tab's session.
  }
}

/** The page the close button returns to. */
export function settingsReturnPath(): string {
  if (lastOutsidePath) return lastOutsidePath;
  try {
    return sessionStorage.getItem(KEY) ?? "/";
  } catch {
    return "/";
  }
}
