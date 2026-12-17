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
const APP_PAGES = /^\/(login|register|forgot-password|reset-password|unsubscribe|admin|cards|inbox(\/.*)?|settings(\/.*)?|b\/.*|t\/.*|import\/.*)?$/;
// An allowlist: everything else of /api/ (login, tokens, admin, import, chat, search, event
// streams) is never kept. Attachments are kept only when they turn out to be pictures.
const JSON_READS = [
  /^\/api\/me$/,
  /^\/api\/boards(\/archived)?$/,
  /^\/api\/boards\/[^/]+(\/archived)?$/,
  /^\/api\/cards\/[^/]+(\/links|\/activity)?$/,
  /^\/api\/teams(\/[^/]+)?$/,
  /^\/api\/notifications(\/unread-count)?$/,
  /^\/api\/inbox$/,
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
      .then(() => self.clients.claim())
      // Not awaited: a slow answer must not hold up the activation.
      .then(() => void dropBoardsWithoutAccess()),
  );
});

self.addEventListener("message", (event) => {
  const apply = {
    identity: applyIdentity,
    "logout-pending": applyLogoutPending,
    "check-board-access": dropBoardsWithoutAccess,
    "forget-boards": ({ boardIds }) => inTurn(() => forgetBoards(new Set(boardIds))),
  }[event.data?.type];
  if (apply) event.waitUntil(apply(event.data).then(() => event.ports[0]?.postMessage("done")));
});

// Web Push, see "Web Push and mail copies" in docs/design.md. Once a browser has a subscription this
// worker is its notifier: the page's tabs show no desktop notifications then.
const NOTIFICATION_ICON = "/icon-192.png";
const GENERIC_NOTIFICATION = { title: "Lanes", body: "You have a new notification" };
const PUSH_RESUBSCRIBE_HEADERS = { "Content-Type": "application/json", "X-Requested-With": "lanes" };
// On WebKit (Safari, and every browser on iOS) a push that shows nothing gets the permission of the site revoked.
const IS_WEBKIT = /AppleWebKit/.test(navigator.userAgent) && !/(Chrome|Chromium|Edg|OPR)\//.test(navigator.userAgent);

// Showing takes its turn with the identity changes of the page, so that a notification is judged
// by the identity that is current when it is shown, and what a logout or an account switch closes
// is closed after it.
self.addEventListener("push", (event) => event.waitUntil(inTurn(() => showPush(event))));

/** The payload of a push, or null when it is not one of ours. */
function readPush(event) {
  try {
    const payload = event.data?.json();
    return payload && typeof payload === "object" && payload.v === 1 ? payload : null;
  } catch {
    return null;
  }
}

async function showPush(event) {
  const payload = readPush(event);
  const { userId } = await readIdentity();
  // A push for somebody else, or while nobody is logged in here, must not show its text to
  // whoever uses this browser now: the browser leaves push and shows the generic notification.
  if (!payload || !userId || payload.user_id !== userId) {
    if (payload) await (await self.registration.pushManager.getSubscription())?.unsubscribe();
    return self.registration.showNotification(GENERIC_NOTIFICATION.title, { body: GENERIC_NOTIFICATION.body, tag: "notification", icon: NOTIFICATION_ICON });
  }
  // The desktop notifier's rule "only when the tab is hidden". Not on WebKit, which needs every push shown.
  if (payload.only_hidden && !IS_WEBKIT && (await hasOpenWindow())) return;
  try {
    if (typeof payload.unread === "number") await self.navigator.setAppBadge?.(payload.unread);
  } catch {
    // no badge: not supported here, or not allowed
  }
  return self.registration.showNotification(payload.title, {
    body: payload.body,
    tag: payload.tag,
    icon: NOTIFICATION_ICON,
    badge: NOTIFICATION_ICON,
    data: { url: payload.url, channelId: payload.channel_id, userId: payload.user_id },
  });
}

/** What was shown for an account does not stay on the screen after a logout or a switch to another account. */
async function closeNotifications() {
  for (const notification of await self.registration.getNotifications()) notification.close();
}

/** Whether a window of the app is visible or has the focus: it shows the notification itself. */
async function hasOpenWindow() {
  const windows = await self.clients.matchAll({ type: "window", includeUncontrolled: true });
  return windows.some((client) => client.visibilityState === "visible" || client.focused);
}

self.addEventListener("notificationclick", (event) => {
  event.notification.close();
  // In turn with the identity changes, so that the account it is checked against is still the one when the window is told.
  event.waitUntil(inTurn(() => openFromNotification(event.notification.data ?? {})));
});

/** A path of this origin, or null: the worker follows no address that points elsewhere. */
function ownPath(url) {
  if (typeof url !== "string") return null;
  try {
    const target = new URL(url, self.location.origin);
    return target.origin === self.location.origin ? target.pathname + target.search + target.hash : null;
  } catch {
    return null;
  }
}

async function openFromNotification({ url, channelId, userId }) {
  // A notification of another account (shown before an account switch that did not close it) is
  // not followed. The generic one has no user and no destination.
  if (userId && userId !== (await readIdentity()).userId) return;
  const path = ownPath(url) ?? "/";
  const windows = await self.clients.matchAll({ type: "window", includeUncontrolled: true });
  const app = windows.find((client) => new URL(client.url).origin === self.location.origin);
  if (!app) return self.clients.openWindow(path);
  await app.focus();
  app.postMessage({ type: "open", url: path, channel_id: channelId ?? null });
}

// The browser replaced the subscription (the push service changed it, or it expired). The cookie of
// the page goes with this request, so no token lives in the worker. If it fails, the page repairs
// the subscription at its next visit.
self.addEventListener("pushsubscriptionchange", (event) => event.waitUntil(resubscribe(event)));

function bytesOfBase64Url(text) {
  const padded = text.replaceAll("-", "+").replaceAll("_", "/").padEnd(Math.ceil(text.length / 4) * 4, "=");
  return Uint8Array.from(atob(padded), (character) => character.charCodeAt(0));
}

function base64UrlOfBytes(buffer) {
  return btoa(String.fromCharCode(...new Uint8Array(buffer))).replaceAll("+", "-").replaceAll("/", "_").replace(/=+$/, "");
}

async function resubscribe(event) {
  if (!(await readIdentity()).userId) return;
  const configResponse = await fetch("/api/me/push/config", { headers: { "X-Requested-With": "lanes" } });
  const config = configResponse.ok ? await configResponse.json() : null;
  if (!config?.enabled) return;
  const subscription = event.newSubscription ?? (await self.registration.pushManager.subscribe({ userVisibleOnly: true, applicationServerKey: bytesOfBase64Url(config.vapid_public_key) }));
  const response = await fetch("/api/me/push-subscriptions", {
    method: "PUT",
    headers: PUSH_RESUBSCRIBE_HEADERS,
    body: JSON.stringify({
      endpoint: subscription.endpoint,
      keys: { p256dh: base64UrlOfBytes(subscription.getKey("p256dh")), auth: base64UrlOfBytes(subscription.getKey("auth")) },
      // Sent so that the server can tell a device that was removed from another device.
      old_endpoint: event.oldSubscription?.endpoint ?? "",
    }),
  });
  if (response.status === 410) await subscription.unsubscribe();
}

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
    // items, comments only) would outlive the refresh that follows a change of the viewer's role. The
    // inbox's archive (?archived=true) is no variant either: only the plain open list is kept.
    if ((path.endsWith("/activity") || path === "/api/inbox") && url.search) return null;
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
// health probe and the registration info of the login page (both carry nothing of a user) and the
// logout itself get through, and a navigation gets the shell, which shows the login page.
async function answerWhileLoggingOut(event, path) {
  const { request } = event;
  if (request.mode === "navigate") return (await caches.match(APP_PAGE, SHELL_MATCH)) ?? (await caches.match(OFFLINE_PAGE, SHELL_MATCH));
  const isShellFile = path.startsWith("/assets/") || (path !== "/" && SHELL_FILES.includes(path));
  if (request.method === "GET" && isShellFile) return answerFromCache(request);
  // The registration info is fetched by the worker itself, from its canonical address and without
  // credentials: a request of the page may carry the session cookie, a query or other headers.
  if (request.method === "GET" && path === "/api/auth/registration") return fetch(new Request("/api/auth/registration", { credentials: "omit", redirect: "error" }));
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
  // The kept page is what the worker serves offline, so it keeps the security headers of the answer.
  const headers = { "Content-Type": "text/html; charset=utf-8" };
  for (const name of ["Content-Security-Policy", "Referrer-Policy"]) {
    if (response.headers.has(name)) headers[name] = response.headers.get(name);
  }
  await (await caches.open(SHELL_CACHE)).put(APP_PAGE, new Response(html, { headers }));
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
    if (before.userId !== userId) await closeNotifications();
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

const SAVED_BOARD = /^\/api\/boards\/([^/]+)(\/archived)?$/;
const SAVED_CARD = /^\/api\/cards\/([^/]+)(\/links|\/activity|\/link-preview-image)?$/;
const BOARDS_PER_ACCESS_CHECK = 100;
const ACCESS_CHECK_TIMEOUT_MS = 10000;
const PHOTO_PREFIX = "image:";

/** The path the server sees for a saved entry, spelled like route() matches it. */
const savedPath = (request) => normalizedPath(new URL(request.url));

/**
 * What the saved data says about boards: the id of every board it holds something of (a board's
 * own answer or the board a saved card names), the saved answers of boards, and the saved cards
 * by id (null for an answer that cannot be read: its board is unknown).
 */
async function inventory(data) {
  const readJson = async (request) => (await data.match(request))?.json().catch(() => null) ?? null;
  const boardIds = new Set();
  const boardViews = [];
  const cards = new Map();
  for (const request of await data.keys()) {
    const path = savedPath(request);
    const [, boardId] = SAVED_BOARD.exec(path) ?? [];
    const [, cardId, part] = SAVED_CARD.exec(path) ?? [];
    if (boardId && boardId !== "archived") {
      boardIds.add(boardId);
      boardViews.push({ boardId, view: await readJson(request) });
    } else if (cardId && !part) {
      const card = await readJson(request);
      cards.set(cardId, card);
      if (card?.board_id) boardIds.add(card.board_id);
    }
  }
  return { boardIds, boardViews, cards };
}

/**
 * Asks the server which of the saved boards the user can still open and deletes the copies of the
 * others. Run when the app starts or is back online and at activation. Without a connection, or
 * with an error answer, nothing is deleted (a denial on a read purges everything anyway).
 */
async function dropBoardsWithoutAccess() {
  try {
    if (!(await readIdentity()).isSaving) return;
    // A purge (another user, a logout) while the server was asked makes the answer one about
    // somebody else's data: then nothing is deleted.
    const startedIn = generation;
    const { boardIds } = await inventory(await caches.open(DATA_CACHE));
    const ids = [...boardIds];
    const lostIds = new Set();
    for (let start = 0; start < ids.length; start += BOARDS_PER_ACCESS_CHECK) {
      const asked = ids.slice(start, start + BOARDS_PER_ACCESS_CHECK);
      const response = await fetch(`/api/me/board-access?boards=${asked.join(",")}`, { signal: AbortSignal.timeout(ACCESS_CHECK_TIMEOUT_MS) });
      if (!response.ok) return;
      const { boards } = await response.json();
      for (const id of asked) if (!boards.includes(id)) lostIds.add(id);
    }
    if (lostIds.size) await inTurn(async () => generation === startedIn && forgetBoards(lostIds));
  } catch (error) {
    // No connection: the check is made again when the app is back online.
    console.info("checking access to the saved boards failed", error);
  }
}

/**
 * Deletes everything saved for the boards: the board and its archive, its cards with their links,
 * activity, link preview picture and attachments, the covers and the background photo. A card's
 * saved answer says which board it is on; what is saved of a card without a readable answer goes
 * too, its board being unknown. The lists of boards go as well, since they would still show the
 * board. Runs in a turn.
 */
async function forgetBoards(boardIds) {
  // An answer for one of these boards that is still on its way must not be saved afterwards.
  generation++;
  const [data, images] = await Promise.all([caches.open(DATA_CACHE), caches.open(IMAGE_CACHE)]);
  const { boardViews, cards } = await inventory(data);
  const isForgotten = (cardId) => !cards.get(cardId) || boardIds.has(cards.get(cardId).board_id);

  const pictures = new Set();
  for (const [cardId, card] of cards) {
    if (isForgotten(cardId)) card?.attachments?.forEach((attachment) => pictures.add(`/api/attachments/${attachment.id}`));
  }
  for (const { boardId, view } of boardViews) {
    if (!boardIds.has(boardId)) continue;
    view?.cards?.forEach((card) => card.cover_attachment_id && pictures.add(`/api/attachments/${card.cover_attachment_id}`));
    const background = view?.board?.background;
    if (background?.startsWith(PHOTO_PREFIX)) pictures.add(`/api/background-photos/${background.slice(PHOTO_PREFIX.length)}`);
  }

  for (const request of await data.keys()) {
    const path = savedPath(request);
    const [, boardId] = SAVED_BOARD.exec(path) ?? [];
    const [, cardId] = SAVED_CARD.exec(path) ?? [];
    const isBoardList = path === "/api/boards" || path === "/api/boards/archived";
    if (isBoardList || boardIds.has(boardId) || (cardId && isForgotten(cardId))) await data.delete(request);
  }
  for (const request of await images.keys()) {
    const path = savedPath(request);
    const [, cardId] = SAVED_CARD.exec(path) ?? [];
    if ((cardId && isForgotten(cardId)) || pictures.has(path)) await images.delete(request);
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
