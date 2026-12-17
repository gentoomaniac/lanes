/**
 * Where a logged-out visitor is sent back to after logging in: the page with its query, which
 * some links depend on (/settings/preferences?confirm-mail=... of the confirmation mail).
 */
export function loginReturnPath(location: { pathname: string; search: string }): string {
  return location.pathname + location.search;
}
