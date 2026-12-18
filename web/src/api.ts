// A small typed fetch wrapper. Every request carries the CSRF header the server requires on
// mutations; a 401 tells the session that the login is gone. Each tab also names itself, so that
// the events its own changes cause can be told apart from other people's (see liveEvents.ts).

import { ApiError, fromFetch, fromXhr, type HttpResult, settle } from "./httpResult";
import { isOffline,reportNetworkFailure } from "./online";
import { isLogoutPending } from "./pendingLogout";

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

let askForCode: (() => Promise<string>) | null = null;

/** The code dialog registers here: it resolves with the code the person typed, rejects when cancelled. */
export function setCodePrompt(prompt: (() => Promise<string>) | null) {
  askForCode = prompt;
}

/**
 * Sensitive actions answer 403 password_required until the password was confirmed recently
 * (see "Confirming the password" in docs/design.md), and code_required when the account has
 * two-step verification on and the action needs a current code. Both are handled here for every
 * request: ask once, then retry (the code goes into the JSON body as `code`).
 */
async function request<T>(method: Method, path: string, body?: unknown, asText = false): Promise<T> {
  let sentBody = body;
  let hasAskedForPassword = false;
  let hasAskedForCode = false;
  for (;;) {
    try {
      return await send<T>(method, path, sentBody, asText);
    } catch (error) {
      if (!(error instanceof ApiError)) throw error;
      if (error.code === "password_required" && askForPassword && !hasAskedForPassword) {
        hasAskedForPassword = true;
        await askForPassword().catch(() => {
          throw error;
        });
      } else if (error.code === "code_required" && askForCode && !hasAskedForCode && isJsonObject(sentBody)) {
        hasAskedForCode = true;
        const code = await askForCode().catch(() => {
          throw error;
        });
        sentBody = { ...sentBody, code };
      } else {
        throw error;
      }
    }
  }
}

function isJsonObject(body: unknown): body is Record<string, unknown> {
  return typeof body === "object" && body !== null && !(body instanceof FormData) && !Array.isArray(body);
}

const OFFLINE_MESSAGE = "You're offline. Changes are off until you're back online.";
const LOGGING_OUT_MESSAGE = "Finishing the logout. Try again in a moment.";
/**
 * The one read that carries nothing of a user and that the login page needs right after a logout:
 * it stays allowed while a logout is pending. It is sent without the session cookie, so that the
 * server cannot count it as activity of a user who is logging out.
 */
const PUBLIC_PATH = "/auth/registration";

/**
 * A 401 may be a request that left with the old cookie while another tab confirmed the password
 * and the server replaced the session secret. The browser's cookie jar already holds the new one,
 * so the login is only treated as gone when one fresh GET /api/me with it gets a 401 too (never
 * more than one, so this cannot loop). Both transports go through here. A fresh answer that is
 * no answer leaves the login unknown, not ended. Only a read of /me can take the fresh answer as
 * its own; a write that got 401 did not happen.
 */
async function recheckLogin<T>(result: HttpResult<T>, canTakeFreshAnswer: boolean): Promise<HttpResult<T>> {
  if (result.kind !== "unauthorized") return result;
  const fresh = await fromFetch<T>(() =>
    // While a logout is pending nothing authenticated goes out, not even this.
    isLogoutPending()
      ? Promise.resolve(new Response(null, { status: 401 }))
      : fetch("/api/me", { headers: { "X-Requested-With": "lanes", "X-Client-Id": clientId } }),
  );
  if (fresh.kind === "unavailable") return fresh;
  if (fresh.kind === "unauthorized") onUnauthorized();
  else if (canTakeFreshAnswer) return fresh;
  return result;
}

async function send<T>(method: Method, path: string, body?: unknown, asText = false): Promise<T> {
  // The UI is read-only offline; this catches a write that raced the switch.
  if (method !== "GET" && isOffline()) throw new ApiError(0, OFFLINE_MESSAGE);
  // Nothing authenticated goes out between a logout that did not reach the server and its end.
  const isPublicRead = method === "GET" && path === PUBLIC_PATH;
  if (isLogoutPending() && path !== "/auth/logout" && !isPublicRead) throw new ApiError(0, LOGGING_OUT_MESSAGE);
  const result = await fromFetch<T>(() =>
    fetch("/api" + path, {
      method,
      credentials: isPublicRead ? "omit" : "same-origin",
      headers: {
        "X-Requested-With": "lanes",
        "X-Client-Id": clientId,
        // A FormData body sets its own multipart Content-Type, with the boundary.
        ...(body === undefined || body instanceof FormData ? {} : { "Content-Type": "application/json" }),
      },
      body: body === undefined || body instanceof FormData ? body : JSON.stringify(body),
    }),
    asText,
  );
  const isRead = method === "GET";
  return settle(await recheckLogin(result, isRead && path === "/me"), () => reportNetworkFailure({ isRead }));
}

/** Uploads the file as multipart form data. fetch cannot report upload progress, XHR can. */
async function upload<T>(path: string, file: File, onProgress: (fraction: number) => void, method: "POST" | "PUT" = "POST"): Promise<T> {
  if (isOffline()) throw new ApiError(0, OFFLINE_MESSAGE);
  if (isLogoutPending()) throw new ApiError(0, LOGGING_OUT_MESSAGE);
  const request = new XMLHttpRequest();
  request.open(method, "/api" + path);
  request.setRequestHeader("X-Requested-With", "lanes");
  request.setRequestHeader("X-Client-Id", clientId);
  request.upload.onprogress = (event) => event.lengthComputable && onProgress(event.loaded / event.total);
  const form = new FormData();
  form.append("file", file);
  const result = await fromXhr<T>(request, () => request.send(form));
  return settle(await recheckLogin(result, false), () => reportNetworkFailure());
}

export const api = {
  upload,
  get: <T>(path: string) => request<T>("GET", path),
  post: <T>(path: string, body: unknown = {}) => request<T>("POST", path, body),
  /** A POST whose answer is a file: its text as the server wrote it, not parsed and printed again. */
  postForText: (path: string) => request<string>("POST", path, undefined, true),
  put: <T = void>(path: string, body?: unknown) => request<T>("PUT", path, body),
  patch: <T>(path: string, body: unknown) => request<T>("PATCH", path, body),
  delete: <T = void>(path: string) => request<T>("DELETE", path),
};

export function errorMessage(error: unknown): string {
  return error instanceof Error ? error.message : String(error);
}
