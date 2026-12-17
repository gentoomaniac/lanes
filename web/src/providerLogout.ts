/** The answer of POST /auth/logout: a body only when the session came from the OIDC provider and it wants the browser to sign out there too. */
export interface LogoutAnswer {
  end_session_url?: unknown;
}

/** Where to send the browser after a confirmed logout; null stays on the login page. Only an http or https address is followed. */
export function providerLogoutUrl(answer: LogoutAnswer | undefined): string | null {
  const url = answer?.end_session_url;
  return typeof url === "string" && /^https?:\/\//.test(url) ? url : null;
}
