// The service worker, see "Installable app" in docs/design.md. vite.config.ts turns this template
// into dist/sw.js, filling in the files of the build.
const SHELL_CACHE = "lanes-shell-__BUILD_VERSION__";
const SHELL_FILES = __SHELL_FILES__;
const APP_PAGE = "/";
const OFFLINE_PAGE = "/offline.html";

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
      .then(() => self.clients.claim()),
  );
});

self.addEventListener("fetch", (event) => {
  const { request } = event;
  const url = new URL(request.url);
  if (request.method !== "GET" || url.origin !== self.location.origin) return;
  // Also a navigation to the server, like the download link of an attachment, goes to the network.
  if (url.pathname.startsWith("/api/") || url.pathname === "/mcp") return;

  if (request.mode === "navigate") {
    event.respondWith(answerNavigation(request));
  } else if (url.pathname.startsWith("/assets/")) {
    event.respondWith(answerFromCacheFirst(request));
  }
});

// Only the app shell is stored, never anything of a user: /api/ and /mcp requests are not
// answered here, so they always go to the network.
async function answerNavigation(request) {
  try {
    const response = await fetch(request);
    if (response.ok) await (await caches.open(SHELL_CACHE)).put(APP_PAGE, response.clone());
    return response;
  } catch {
    return (await caches.match(APP_PAGE)) ?? (await caches.match(OFFLINE_PAGE));
  }
}

// Files under /assets/ have the hash of their content in the name, so a cached copy never goes stale.
async function answerFromCacheFirst(request) {
  const cached = await caches.match(request);
  if (cached) return cached;
  const response = await fetch(request);
  if (response.ok) await (await caches.open(SHELL_CACHE)).put(request, response.clone());
  return response;
}
