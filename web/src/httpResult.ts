// What an API answer means, decided in one place for both transports: fetch for ordinary
// requests and XMLHttpRequest for uploads (which report progress). Each transport only turns its
// answer into a HttpResult; classification and the errors thrown for a result are shared, so a
// failure mode handled for one cannot be missing from the other (httpResult.test.ts runs every
// case against both). Nothing here replays a request: a failed write is reported, never repeated.

export class ApiError extends Error {
  readonly status: number;
  /** The server's stable name of the error, e.g. "password_required". */
  readonly code?: string;

  // No parameter properties: the unit tests run this file through node's type stripping.
  constructor(status: number, message: string, code?: string) {
    super(message);
    this.status = status;
    this.code = code;
  }
}

/** No answer from the backend: the connection failed, or the web server answered in place of a backend that is down. */
export class BackendDownError extends ApiError {}

/** An answer with its body read. */
interface RawAnswer {
  status: number;
  statusText: string;
  contentType: string | null;
  body: string;
}

interface Problem {
  status: number;
  message: string;
  code?: string;
}

export type HttpResult<T> =
  /** A 2xx answer; data is undefined for a 204. */
  | { kind: "success"; data: T }
  /** A 401. Only one that is confirmed (see recheckLogin in api.ts) may end the login. */
  | ({ kind: "unauthorized" } & Problem)
  /** Nothing is known about the request: no answer, a body cut off, or the web server's error page for a backend that is down. */
  | { kind: "unavailable"; status: number }
  /** The backend answered with an error, or with a success that cannot be read. */
  | ({ kind: "failure" } & Problem);

const UNREADABLE_ANSWER = "The server's answer could not be read.";
const SERVER_UNREACHABLE = "The server can't be reached.";

const NO_ANSWER: HttpResult<never> = { kind: "unavailable", status: 0 };

/**
 * Whether an answer is the web server's error page for a backend that is down (a deploy, a
 * restart). The app itself answers 502 and 503 as well (Trello not reachable, a busy server) but
 * always with JSON, and that is an ordinary error: it must not look like an outage.
 */
function isGatewayPage(answer: RawAnswer): boolean {
  return [502, 503, 504].includes(answer.status) && !answer.contentType?.includes("application/json");
}

function parseJson(body: string): unknown {
  try {
    return JSON.parse(body);
  } catch {
    return undefined;
  }
}

/** With asText a 2xx body is the data as it came (a download), not parsed. */
function classify<T>(answer: RawAnswer, asText = false): HttpResult<T> {
  if (isGatewayPage(answer)) return { kind: "unavailable", status: answer.status };
  if (answer.status === 204) return { kind: "success", data: undefined as T };
  const isSuccess = answer.status >= 200 && answer.status < 300;
  if (asText && isSuccess) return { kind: "success", data: answer.body as T };
  const json = parseJson(answer.body);
  if (isSuccess) {
    return json === undefined ? { kind: "failure", status: 0, message: UNREADABLE_ANSWER } : { kind: "success", data: json as T };
  }
  // nginx answers an oversized body with an HTML page, so the error may not be JSON.
  const problem = (json ?? {}) as { error?: string; code?: string };
  const fallback = answer.status === 413 ? "The file is too large." : answer.statusText;
  const failure = { status: answer.status, message: problem.error ?? fallback, code: problem.code };
  return answer.status === 401 ? { kind: "unauthorized", ...failure } : { kind: "failure", ...failure };
}

/** Runs a fetch and classifies its answer; a rejection or a body that is cut off is no answer. */
export async function fromFetch<T>(doFetch: () => Promise<Response>, asText = false): Promise<HttpResult<T>> {
  try {
    const response = await doFetch();
    return classify({ status: response.status, statusText: response.statusText, contentType: response.headers.get("Content-Type"), body: await response.text() }, asText);
  } catch {
    return NO_ANSWER;
  }
}

/** The parts of XMLHttpRequest that fromXhr uses. */
export type XhrLike = Pick<XMLHttpRequest, "status" | "statusText" | "responseText" | "getResponseHeader" | "onload" | "onerror" | "onabort" | "ontimeout">;

/** Starts the request and classifies how it ends; any ending without an answer is no answer. */
export function fromXhr<T>(request: XhrLike, start: () => void): Promise<HttpResult<T>> {
  return new Promise((resolve) => {
    request.onerror = request.onabort = request.ontimeout = () => resolve(NO_ANSWER);
    request.onload = () =>
      resolve(classify({ status: request.status, statusText: request.statusText, contentType: request.getResponseHeader("Content-Type"), body: request.responseText }));
    start();
  });
}

/**
 * Returns what a result carries or throws what it means. A request without an answer is reported
 * (reportUnavailable) so that the connection gets probed.
 */
export function settle<T>(result: HttpResult<T>, reportUnavailable: () => void): T {
  switch (result.kind) {
    case "success":
      return result.data;
    case "unavailable":
      reportUnavailable();
      throw new BackendDownError(result.status, SERVER_UNREACHABLE);
    default:
      throw new ApiError(result.status, result.message, result.code);
  }
}
