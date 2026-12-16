// A small typed fetch wrapper. Every request carries the CSRF header the server requires on
// mutations; a 401 tells the session that the login is gone. Each tab also names itself, so that
// the events its own changes cause can be told apart from other people's (see liveEvents.ts).

import { isGatewayError, isTransportFailure } from "./gateway";
import { isOffline,reportNetworkFailure } from "./online";
import { isLogoutPending } from "./pendingLogout";

export class ApiError extends Error {
  constructor(
    readonly status: number,
    message: string,
    /** The server's stable name of the error, e.g. "password_required". */
    readonly code?: string,
  ) {
    super(message);
  }
}

/** The web server answered in place of a backend that is down: nothing is known about the request. */
export class BackendDownError extends ApiError {}

type Method = "GET" | "POST" | "PUT" | "PATCH" | "DELETE";

/** Random per tab; not crypto.randomUUID, which browsers only offer on secure origins. */
export const clientId = Array.from(crypto.getRandomValues(new Uint8Array(12)), (byte) => byte.toString(16).padStart(2, "0")).join("");

let onUnauthorized: () => void = () => {};

/** The session registers here to be told about 401 responses. */
export function setUnauthorizedHandler(handler: () => void) {
  onUnauthorized = handler;
}

let askForPassword: (() => Promise<void>) | null = null;

/** The password dialog registers here: it resolves once the password was confirmed, rejects when cancelled. */
export function setPasswordPrompt(prompt: (() => Promise<void>) | null) {
  askForPassword = prompt;
}

/**
 * Sensitive actions answer 403 password_required until the password was confirmed recently
 * (see "Confirming the password" in docs/design.md). That is handled here for every request:
 * ask once, then retry.
 */
async function request<T>(method: Method, path: string, body?: unknown): Promise<T> {
  try {
    return await send<T>(method, path, body);
  } catch (error) {
    if (!(error instanceof ApiError) || error.code !== "password_required" || !askForPassword) throw error;
    await askForPassword().catch(() => {
      throw error;
    });
    return send<T>(method, path, body);
  }
}

/**
 * A 401 may be a request that left with the old cookie while another tab confirmed the password
 * and the server replaced the session secret. The browser's cookie jar already holds the new one,
 * so the login is only treated as gone when one fresh GET /api/me with it gets a 401 too (never
 * more than one, so this cannot loop).
 */
const fetchMe = () =>
  // While a logout is pending nothing authenticated goes out, not even this.
  isLogoutPending()
    ? Promise.resolve(new Response(null, { status: 401 }))
    : fetch("/api/me", { headers: { "X-Requested-With": "lanes", "X-Client-Id": clientId } }).catch((error) => {
        reportNetworkFailure({ isRead: true });
        throw error;
      });

const OFFLINE_MESSAGE = "You're offline. Changes are off until you're back online.";
const LOGGING_OUT_MESSAGE = "Finishing the logout. Try again in a moment.";

async function send<T>(method: Method, path: string, body?: unknown): Promise<T> {
  // The UI is read-only offline; this catches a write that raced the switch.
  if (method !== "GET" && isOffline()) throw new ApiError(0, OFFLINE_MESSAGE);
  // Nothing authenticated goes out between a logout that did not reach the server and its end.
  if (isLogoutPending() && path !== "/auth/logout") throw new ApiError(0, LOGGING_OUT_MESSAGE);
  let response = await fetch("/api" + path, {
    method,
    headers: {
      "X-Requested-With": "lanes",
      "X-Client-Id": clientId,
      // A FormData body sets its own multipart Content-Type, with the boundary.
      ...(body === undefined || body instanceof FormData ? {} : { "Content-Type": "application/json" }),
    },
    body: body === undefined || body instanceof FormData ? body : JSON.stringify(body),
  }).catch((error) => {
    reportNetworkFailure({ isRead: method === "GET" });
    throw error;
  });
  const failIfBackendDown = (answer: Response) => {
    if (!isGatewayError(answer)) return;
    reportNetworkFailure({ isRead: method === "GET" });
    throw new BackendDownError(answer.status, "The server can't be reached.");
  };
  failIfBackendDown(response);
  if (response.status === 401) {
    const fresh = await fetchMe();
    // A 401 followed by the web server's error page leaves the login unknown, not ended.
    failIfBackendDown(fresh);
    if (fresh.status === 401) onUnauthorized();
    // Only a read of /me can take the current answer; a write that got 401 did not happen.
    else if (method === "GET" && path === "/me") response = fresh;
  }
  if (!response.ok) {
    const problem = await readJson(response, method).catch(() => null);
    throw new ApiError(response.status, problem?.error ?? response.statusText, problem?.code);
  }
  if (response.status === 204) return undefined as T;
  return readJson(response, method);
}

/** A body that is cut off after the headers arrived is a failed request like any other. */
function readJson(response: Response, method: Method) {
  return response.json().catch((error) => {
    if (isTransportFailure(error)) reportNetworkFailure({ isRead: method === "GET" });
    throw error;
  });
}

/** Uploads the file as multipart form data. fetch cannot report upload progress, XHR can. */
function upload<T>(path: string, file: File, onProgress: (fraction: number) => void, method: "POST" | "PUT" = "POST"): Promise<T> {
  return new Promise((resolve, reject) => {
    if (isOffline()) return reject(new ApiError(0, OFFLINE_MESSAGE));
    if (isLogoutPending()) return reject(new ApiError(0, LOGGING_OUT_MESSAGE));
    const request = new XMLHttpRequest();
    request.open(method, "/api" + path);
    request.setRequestHeader("X-Requested-With", "lanes");
    request.setRequestHeader("X-Client-Id", clientId);
    request.upload.onprogress = (event) => event.lengthComputable && onProgress(event.loaded / event.total);
    request.onerror = () => reject(new ApiError(0, "The upload failed. Check the connection."));
    request.onload = () => {
      if (request.status === 401) void fetchMe().then((fresh) => fresh.status === 401 && onUnauthorized());
      if (request.status < 200 || request.status >= 300) {
        // nginx answers an oversized body with an HTML page, so the error may not be JSON.
        let message = request.status === 413 ? "The file is too large." : request.statusText;
        try {
          message = JSON.parse(request.responseText).error ?? message;
        } catch {
          // keep the status text
        }
        return reject(new ApiError(request.status, message));
      }
      resolve(JSON.parse(request.responseText));
    };
    const form = new FormData();
    form.append("file", file);
    request.send(form);
  });
}

export const api = {
  upload,
  get: <T>(path: string) => request<T>("GET", path),
  post: <T>(path: string, body: unknown = {}) => request<T>("POST", path, body),
  put: <T = void>(path: string, body?: unknown) => request<T>("PUT", path, body),
  patch: <T>(path: string, body: unknown) => request<T>("PATCH", path, body),
  delete: <T = void>(path: string) => request<T>("DELETE", path),
};

export function errorMessage(error: unknown): string {
  return error instanceof Error ? error.message : String(error);
}
