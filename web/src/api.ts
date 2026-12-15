// A small typed fetch wrapper. Every request carries the CSRF header the server requires on
// mutations; a 401 tells the session that the login is gone. Each tab also names itself, so that
// the events its own changes cause can be told apart from other people's (see liveEvents.ts).

export class ApiError extends Error {
  constructor(
    readonly status: number,
    message: string,
  ) {
    super(message);
  }
}

type Method = "GET" | "POST" | "PUT" | "PATCH" | "DELETE";

/** Random per tab; not crypto.randomUUID, which browsers only offer on secure origins. */
export const clientId = Array.from(crypto.getRandomValues(new Uint8Array(12)), (byte) => byte.toString(16).padStart(2, "0")).join("");

let onUnauthorized: () => void = () => {};

/** The session registers here to be told about 401 responses. */
export function setUnauthorizedHandler(handler: () => void) {
  onUnauthorized = handler;
}

async function request<T>(method: Method, path: string, body?: unknown): Promise<T> {
  const response = await fetch("/api" + path, {
    method,
    headers: {
      "X-Requested-With": "lanes",
      "X-Client-Id": clientId,
      // A FormData body sets its own multipart Content-Type, with the boundary.
      ...(body === undefined || body instanceof FormData ? {} : { "Content-Type": "application/json" }),
    },
    body: body === undefined || body instanceof FormData ? body : JSON.stringify(body),
  });
  if (response.status === 401) onUnauthorized();
  if (!response.ok) {
    const problem = await response.json().catch(() => null);
    throw new ApiError(response.status, problem?.error ?? response.statusText);
  }
  if (response.status === 204) return undefined as T;
  return response.json();
}

/** Uploads the file as multipart form data. fetch cannot report upload progress, XHR can. */
function upload<T>(path: string, file: File, onProgress: (fraction: number) => void, method: "POST" | "PUT" = "POST"): Promise<T> {
  return new Promise((resolve, reject) => {
    const request = new XMLHttpRequest();
    request.open(method, "/api" + path);
    request.setRequestHeader("X-Requested-With", "lanes");
    request.setRequestHeader("X-Client-Id", clientId);
    request.upload.onprogress = (event) => event.lengthComputable && onProgress(event.loaded / event.total);
    request.onerror = () => reject(new ApiError(0, "The upload failed. Check the connection."));
    request.onload = () => {
      if (request.status === 401) onUnauthorized();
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
