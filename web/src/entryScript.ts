// The page of the app names the script of its build (hashed by Vite); comparing it with the running
// one tells whether the server was updated meanwhile.

/** The app marker of index.html, so that another page (a proxy's error page) is never taken for the app. */
const APP_MARKER = '<meta name="lanes-app"';
const ENTRY_SCRIPT = /<script[^>]*\ssrc="(\/assets\/[^"]+\.js)"/;

/** The entry script of an index.html, or null when the text is not the app's page. */
export function entryScriptOf(html: string): string | null {
  return html.includes(APP_MARKER) ? (ENTRY_SCRIPT.exec(html)?.[1] ?? null) : null;
}

/** Builds a tab remembers having reloaded for; bounded, the oldest is forgotten first. */
const MAX_REMEMBERED_BUILDS = 20;

/**
 * The attempts to remember after a reload for `build`, or null when the tab has reloaded for it
 * before. A set, not just the last one: a rolling deploy can serve A, B, A, B and must not
 * reload for each in turn.
 */
export function withReloadAttempt(attempted: string[], build: string): string[] | null {
  return attempted.includes(build) ? null : [...attempted, build].slice(-MAX_REMEMBERED_BUILDS);
}
