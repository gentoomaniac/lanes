// The service worker, see "Installable app" in docs/design.md. vite.config.ts turns this template
// into dist/sw.js, filling in the files of the build. It expects Lanes on an origin of its own: its
// scope is the whole origin, and it only touches the paths Lanes uses (below).
const SHELL_CACHE = "lanes-shell-__BUILD_VERSION__";
const SHELL_FILES = __SHELL_FILES__;
const APP_PAGE = "/";
const OFFLINE_PAGE = "/offline.html";
// Index.html names itself, so that the shell is never replaced by another app's page.
const APP_MARKER = '<meta name="lanes-app"';
// The servers add Vary: Accept-Encoding, and the page and the worker ask with different headers.
const SHELL_MATCH = { ignoreVary: true };

// What a user has read, kept to show it again offline, only while the page says so (see
// applyIdentity). The JSON of boards and cards is small and is never trimmed for pictures, which
// have their own, smaller cache.
const DATA_CACHE = "lanes-data";
const IMAGE_CACHE = "lanes-images";
const STATE_CACHE = "lanes-state";
const STATE_KEY = "/__state";
const IMAGE_CACHE_MAX_BYTES = 20 * 1024 * 1024;
const DATA_MAX_AGE_MS = 30 * 24 * 60 * 60 * 1000;
const CACHED_AT_HEADER = "X-Lanes-Cached-At";
const SIZE_HEADER = "X-Lanes-Size";

// The pages of the app (App.tsx); other navigations are not ours.
const APP_PAGES = /^\/(login|register|forgot-password|reset-password|admin|b\/.*|t\/.*|import\/.*)?$/;
// An allowlist: everything else of /api/ (login, tokens, admin, import, chat, search, event
// streams) is never kept. Attachments are kept only when they turn out to be pictures.
const JSON_READS = [
  /^\/api\/me$/,
  /^\/api\/boards(\/archived)?$/,
  /^\/api\/boards\/[^/]+(\/archived)?$/,
  /^\/api\/cards\/[^/]+(\/links|\/activity)?$/,
  /^\/api\/teams(\/[^/]+)?$/,
  /^\/api\/notifications(\/unread-count)?$/,
];
const IMAGE_READS = [/^\/api\/users\/[^/]+\/avatar$/, /^\/api\/background-photos\/[^/]+$/, /^\/api\/cards\/[^/]+\/link-preview-image$/, /^\/api\/attachments\/[^/]+$/];

// Who the saved data belongs to and whether saving is on, as the page last said. Kept across
// restarts of the worker. `generation` counts the purges since the worker started: an answer that
// was requested before a purge must not be saved after it.
let identity;
let generation = 0;

// Purges and saves take turns, so that a purge never falls between a check and a save.
let queue = Promise.resolve();
const inTurn = (task) => (queue = queue.then(task, task));

readIdentity(); // loaded before the first request, so that the fetch handler can look at it

// A new worker takes over at once. That is safe because the page's code is one bundle that is
// loaded completely: an open board keeps running its old code, and the next navigation gets the
// new index.html from the network (it is fetched network first).
self.addEventListener("install", (event) => {
  event.waitUntil(caches.open(SHELL_CACHE).then((cache) => cache.addAll(SHELL_FILES)).then(() => self.skipWaiting()));
});

self.addEventListener("activate", (event) => {
  event.waitUntil(
    caches
      .keys()
      .then((names) => Promise.all(names.filter((name) => name.startsWith("lanes-shell-") && name !== SHELL_CACHE).map((name) => caches.delete(name))))
      .then(() => inTurn(dropExpiredData))
      .then(() => self.clients.claim()),
  );
});

self.addEventListener("message", (event) => {
  const apply = { identity: applyIdentity, "logout-pending": applyLogoutPending }[event.data?.type];
  if (apply) event.waitUntil(apply(event.data).then(() => event.ports[0]?.postMessage("done")));
});

self.addEventListener("fetch", (event) => {
  const url = new URL(event.request.url);
  if (url.origin !== self.location.origin) return;
  const path = normalizedPath(url);

  // Before the identity is loaded (just after a restart) and while a logout is pending, every
  // request is looked at; otherwise only those the worker has a use for, and the rest are left to
  // the browser (and to tests that intercept requests).
  if (!identity) {
    event.respondWith(readIdentity().then(({ isLoggingOut }) => (isLoggingOut ? answerWhileLoggingOut(event, path) : (route(event, url, path) ?? fetch(event.request)))));
  } else if (identity.isLoggingOut) {
    event.respondWith(answerWhileLoggingOut(event, path));
  } else {
    const answer = route(event, url, path);
    if (answer) event.respondWith(answer);
  }
});

/**
 * The path the server will see: escapes decoded, repeated slashes and dot segments folded. A
 * request must not get past the matching below by spelling /api as /%61pi or /api//me.
 */
function normalizedPath(url) {
  try {
    return new URL(decodeURIComponent(url.pathname).replace(/\/{2,}/g, "/"), url.origin).pathname;
  } catch {
    return url.pathname;
  }
}

/** The answer the worker gives to a request, or null when the request is none of its business. */
function route(event, url, path) {
  const { request } = event;
  if (request.method !== "GET" || path === "/mcp") return null;
  if (path.startsWith("/api/")) {
    // Only the first page of a card's activity as the dialog asks for it is kept: a variant (more or fewer
    // items, comments only) would outlive the refresh that follows a change of the viewer's role.
    if (path.endsWith("/activity") && url.search) return null;
    if (JSON_READS.some((pattern) => pattern.test(path))) return answerRead(event, DATA_CACHE);
    if (IMAGE_READS.some((pattern) => pattern.test(path))) return answerRead(event, IMAGE_CACHE);
    return null;
  }
  if (request.mode === "navigate" && APP_PAGES.test(path)) return answerNavigation(event);
  if (path.startsWith("/assets/")) return answerFromCache(request);
  return null;
}

// While a logout waits to reach the server the session cookie is still valid, so the worker
// itself refuses everything that could carry a user's data: only the files of the app shell, the
// health probe (it carries nothing of a user) and the logout itself get through, and a navigation
// gets the shell, which shows the login page.
async function answerWhileLoggingOut(event, path) {
  const { request } = event;
  if (request.mode === "navigate") return (await caches.match(APP_PAGE, SHELL_MATCH)) ?? (await caches.match(OFFLINE_PAGE, SHELL_MATCH));
  const isShellFile = path.startsWith("/assets/") || (path !== "/" && SHELL_FILES.includes(path));
  if (request.method === "GET" && isShellFile) return answerFromCache(request);
  if (path === "/api/healthz" || (request.method === "POST" && path === "/api/auth/logout")) return fetch(request);
  return Response.json({ error: "Logging out" }, { status: 401 });
}

// The shell is one canonical page, without the query of the address it was fetched for (a
// password reset link has its token there).
async function answerNavigation(event) {
  try {
    const response = await fetch(event.request);
    if (response.ok) event.waitUntil(keepShell(response.clone()));
    return response;
  } catch {
    return (await caches.match(APP_PAGE, SHELL_MATCH)) ?? (await caches.match(OFFLINE_PAGE, SHELL_MATCH));
  }
}

async function keepShell(response) {
  const html = await response.text();
  if (!html.includes(APP_MARKER)) return;
  await (await caches.open(SHELL_CACHE)).put(APP_PAGE, new Response(html, { headers: { "Content-Type": "text/html; charset=utf-8" } }));
}

// Files under /assets/ have the hash of their content in the name, so a cached copy never goes
// stale. Only those of the build are in the cache.
async function answerFromCache(request) {
  return (await caches.match(request, SHELL_MATCH)) ?? fetch(request);
}

/**
 * Network first. A fresh answer is kept, and when the server cannot be reached (a failed request,
 * not an error answer) the kept one is served, with the page told how old it is.
 */
async function answerRead(event, cacheName) {
  const url = new URL(event.request.url);
  const requestedIn = generation;
  let response;
  try {
    response = await fetch(event.request);
  } catch (error) {
    const kept = await serveKept(event, url, cacheName, requestedIn);
    if (kept) return kept;
    throw error;
  }
  // Keeping the answer, or forgetting what it contradicts, must not delay it.
  // A denial may mean that access was taken away (an avatar answers 404 for that, too), and then
  // nothing saved (text or pictures) can be trusted to be allowed still.
  if ([401, 403, 404].includes(response.status)) {
    event.waitUntil(inTurn(purge));
  } else if (response.ok) {
    event.waitUntil(keepRead(url, response.clone(), cacheName, requestedIn).catch((error) => console.error("keeping a read failed", error)));
  }
  return response;
}

async function keepRead(url, response, cacheName, requestedIn) {
  // Only the first page of the notifications is kept: the rest is old and can be long.
  if (url.pathname === "/api/notifications" && url.searchParams.has("before")) return;
  const isPicture = response.headers.get("Content-Type")?.startsWith("image/");
  if (cacheName === IMAGE_CACHE && !isPicture) return;

  const body = await response.blob();
  const headers = new Headers(response.headers);
  headers.set(CACHED_AT_HEADER, new Date().toISOString());
  headers.set(SIZE_HEADER, String(body.size));
  await inTurn(async () => {
    const { isSaving } = await readIdentity();
    if (!isSaving || generation !== requestedIn) return;
    const cache = await caches.open(cacheName);
    await cache.put(url.href, new Response(body, { status: response.status, headers }));
    if (cacheName === IMAGE_CACHE) await trimImages(cache);
  });
}

/**
 * The saved answer for a request that failed, unless a purge happened since the request started
 * (another user may have logged in, or this one out): then the failure stands.
 */
async function serveKept(event, url, cacheName, requestedIn) {
  const client = await self.clients.get(event.clientId);
  const kept = await inTurn(async () => {
    if (generation !== requestedIn) return undefined;
    await dropExpiredData();
    return (await caches.open(cacheName)).match(url.href);
  });
  // No await between this check and the answer.
  if (!kept || generation !== requestedIn) return undefined;
  client?.postMessage({ type: "served-from-cache", cachedAt: kept.headers.get(CACHED_AT_HEADER) });
  return kept;
}

/**
 * The page says who is logged in (null: nobody) and whether this device keeps data for offline
 * reading. Whatever was saved for someone else, or while saving was on and is off now, goes.
 */
async function applyIdentity({ userId, isSaving, operationId }) {
  await inTurn(async () => {
    const before = await readIdentity();
    // The page numbers its messages upwards; one that was overtaken, like a message the page gave
    // up waiting for, must not undo what a later one said (switching saving on, say).
    if (operationId <= before.operationId) return;
    const isSavingNow = isSaving && userId !== null;
    if (before.userId !== userId || (before.isSaving && !isSavingNow)) await purge();
    await writeIdentity({ ...before, userId, isSaving: isSavingNow, operationId });
  });
}

// Kept with the identity, so that it survives a restart of the worker.
async function applyLogoutPending({ isPending }) {
  await inTurn(async () => writeIdentity({ ...(await readIdentity()), isLoggingOut: isPending }));
}

async function readIdentity() {
  if (!identity) {
    const kept = await (await caches.open(STATE_CACHE)).match(STATE_KEY);
    const stored = kept ? await kept.json() : { userId: null, isSaving: false, isLoggingOut: false, operationId: 0 };
    identity ??= stored; // a write that happened meanwhile is newer
  }
  return identity;
}

async function writeIdentity(next) {
  identity = next;
  await (await caches.open(STATE_CACHE)).put(STATE_KEY, Response.json(identity));
}

async function purge() {
  generation++;
  await Promise.all([caches.delete(DATA_CACHE), caches.delete(IMAGE_CACHE)]);
}

async function dropExpiredData() {
  for (const cacheName of [DATA_CACHE, IMAGE_CACHE]) {
    const cache = await caches.open(cacheName);
    for (const request of await cache.keys()) {
      const kept = await cache.match(request);
      if (Date.now() - Date.parse(kept.headers.get(CACHED_AT_HEADER)) > DATA_MAX_AGE_MS) await cache.delete(request);
    }
  }
}

/** Deletes the oldest pictures until the rest fits. */
async function trimImages(cache) {
  const entries = [];
  for (const request of await cache.keys()) {
    const kept = await cache.match(request);
    entries.push({ request, cachedAt: kept.headers.get(CACHED_AT_HEADER), size: Number(kept.headers.get(SIZE_HEADER)) });
  }
  entries.sort((a, b) => b.cachedAt.localeCompare(a.cachedAt));
  let total = 0;
  for (const { request, size } of entries) {
    total += size;
    if (total > IMAGE_CACHE_MAX_BYTES) await cache.delete(request);
  }
}
