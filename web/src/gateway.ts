/**
 * Whether reading a body failed for the connection (cut off, reset) and not because the body is
 * not what was expected: only the latter is a SyntaxError.
 */
export function isTransportFailure(error: unknown): boolean {
  return !(error instanceof SyntaxError);
}

/**
 * Whether an answer is the web server's error page for a backend that is down (a deploy, a
 * restart). The app itself answers 502 and 503 as well (Trello not reachable, a busy server) but
 * always with JSON, and that is an ordinary error: it must not look like an outage.
 */
export function isGatewayError(response: Response): boolean {
  return [502, 503, 504].includes(response.status) && !response.headers.get("Content-Type")?.includes("application/json");
}
