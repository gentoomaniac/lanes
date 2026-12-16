// Browser smoke test: walks through the main flows against a running Lanes (BASE_URL), reports
// console errors and saves screenshots to SHOTS_DIR. Run it with `make e2e`.
import { mkdirSync, writeFileSync } from "node:fs";
import { createServer } from "node:http";
import { crc32, deflateSync } from "node:zlib";
import { fileURLToPath } from "node:url";
import puppeteer, { TimeoutError } from "puppeteer-core";

const baseUrl = process.env.BASE_URL ?? "http://127.0.0.1:15173";
const shotsDir = process.env.SHOTS_DIR ?? `${process.env.HOME}/.cache/trello-work/e2e-shots`;
const chrome = process.env.CHROME ?? "/usr/bin/google-chrome-stable";
mkdirSync(shotsDir, { recursive: true });

const fixture = fileURLToPath(new URL("../../testdata/trello/board.json", import.meta.url));
const problems = [];
let isConnectionCut = false;
let connectionRestoredAt = 0;
/** Statuses a test provokes on purpose (a revoked board answers 404), so that their console errors are no problem. */
const expectedStatus = [];
const unique = Date.now().toString(36);
const email = `e2e-${unique}@example.com`;

const browser = await puppeteer.launch({ executablePath: chrome, headless: true, args: ["--no-sandbox"] });
const page = await browser.newPage();
await page.setViewport({ width: 1280, height: 800 });
let isForbiddenExpected = false; // the wrong password of the visibility dialog
page.on("console", (message) => {
  // The 401 of GET /api/me for logged-out visitors is expected, and so are the failures of requests while the test cut the connection.
  // The browser can deliver the message of a request that failed while cut just after the restore (more often on a busy machine).
  const isLateCutFailure = message.text().includes("ERR_INTERNET_DISCONNECTED") && Date.now() - connectionRestoredAt < 2000;
  const isExpected = message.text().includes("401") || (isConnectionCut && /ERR_INTERNET_DISCONNECTED|ERR_FAILED/.test(message.text())) || isLateCutFailure || expectedStatus.some((status) => message.text().includes(status)) || (isForbiddenExpected && message.text().includes("403"));
  if (message.type() === "error" && !isExpected) problems.push(`console: ${message.text()}`);
});
page.on("pageerror", (error) => problems.push(`pageerror: ${error.message}`));
// The preview server sends the content security policy of nginx; a blocked resource is a problem, whatever the page does with it.
await page.evaluateOnNewDocument(() => {
  document.addEventListener("securitypolicyviolation", (event) => console.error(`CSP violation: ${event.violatedDirective} ${event.blockedURI}`));
});
// The app has its own confirm dialogs; a native one means something still calls window.confirm.
page.on("dialog", (dialog) => {
  problems.push(`native dialog: ${dialog.message()}`);
  void dialog.dismiss();
});

/** A PNG of one colour fading to white: the picture of the test pages. */
function gradientPng(width, height, [red, green, blue]) {
  const chunk = (type, data) => {
    const body = Buffer.concat([Buffer.from(type), data]);
    const size = Buffer.alloc(4);
    size.writeUInt32BE(data.length);
    const checksum = Buffer.alloc(4);
    checksum.writeUInt32BE(crc32(body));
    return Buffer.concat([size, body, checksum]);
  };
  const header = Buffer.alloc(13);
  header.writeUInt32BE(width, 0);
  header.writeUInt32BE(height, 4);
  header.set([8, 2, 0, 0, 0], 8); // 8 bits, RGB
  const rows = Buffer.alloc((width * 3 + 1) * height);
  for (let y = 0; y < height; y++) {
    const fade = y / height;
    for (let x = 0; x < width; x++) {
      const offset = y * (width * 3 + 1) + 1 + x * 3;
      rows.set([red + (255 - red) * fade, green + (255 - green) * fade, blue + (255 - blue) * fade], offset);
    }
  }
  return Buffer.concat([Buffer.from([137, 80, 78, 71, 13, 10, 26, 10]), chunk("IHDR", header), chunk("IDAT", deflateSync(rows)), chunk("IEND", Buffer.alloc(0))]);
}

/** A web page on 127.0.0.1 with Open Graph tags, for the link previews (the e2e build of the server may fetch from exactly this address). */
async function startPreviewSite() {
  const pages = {
    "/mandarin-duck": { title: "Mandarin Duck", description: "A very colourful duck from East Asia.", site: "Birdshop", colour: [200, 90, 30] },
    "/keyboard": { title: "The split keyboard", description: "An ergonomic keyboard with a tenting kit.", site: "Keys", colour: [40, 90, 200] },
  };
  const server = createServer((request, response) => {
    const found = pages[request.url];
    if (request.url.startsWith("/photo")) {
      response.writeHead(200, { "Content-Type": "image/png" }).end(gradientPng(640, 360, pages[`/${request.url.slice(7, -4)}`].colour));
    } else if (found) {
      response.writeHead(200, { "Content-Type": "text/html" });
      response.end(`<!doctype html><html><head><title>${found.title} - ${found.site}</title>
        <meta property="og:title" content="${found.title}"><meta property="og:description" content="${found.description}">
        <meta property="og:site_name" content="${found.site}"><meta property="og:image" content="/photo-${request.url.slice(1)}.png"></head><body></body></html>`);
    } else {
      response.writeHead(404).end();
    }
  });
  // run.sh gives the port: the server was built to fetch from exactly this address and no other local one.
  await new Promise((resolve) => server.listen(Number(process.env.PREVIEW_PORT), "127.0.0.1", resolve));
  return { url: `http://127.0.0.1:${server.address().port}`, close: () => server.close() };
}

const step = (name) => console.log(`- ${name}`);
const shot = (name) => page.screenshot({ path: `${shotsDir}/${name}.png` });
const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));

/**
 * Clicks the first element of the selector whose text contains the given text, waiting up to
 * 5 seconds for it to render (the UI often updates right after an API call). `target` is the
 * page or a frame.
 */
async function clickText(selector, text, target = page) {
  const handle = await target
    .waitForFunction(
      (selector, text) => [...document.querySelectorAll(selector)].find((el) => el.textContent.includes(text)),
      { timeout: 5000 },
      selector,
      text,
    )
    .catch((error) => error);
  const element = handle instanceof Error ? null : handle.asElement();
  if (!element) throw new Error(`no ${selector} with text "${text}"${handle instanceof Error ? ` (${handle.message})` : ""}`);
  await element.click();
}

/**
 * Sets a viewport that switches between phone and desktop emulation and waits until the page has
 * reloaded, which puppeteer does some time after setViewport returns. Without the wait, a
 * selector can match the old page and the click that follows is lost in the reload. The marker
 * lives on the old window, so it is gone once the new page is there.
 */
async function switchViewport(viewport, target = page) {
  await target.evaluate(() => (window.__beforeViewportSwitch = true));
  await target.setViewport(viewport);
  await target
    .waitForFunction(() => !window.__beforeViewportSwitch, { timeout: 10000 })
    .catch((error) => {
      throw new Error(`viewport switch did not reload the page (${error.message})`);
    });
}

/**
 * Opens the board settings from the board menu. A viewport change reloads the page some time
 * after setViewport returns, which takes the button or the opened page away again; so it
 * clicks until the settings are there. `section` is the sidebar page to go to.
 */
async function openBoardSettings(section) {
  for (let attempt = 1; attempt <= 3; attempt++) {
    // A late click on the menu button would not matter on the settings page, which has none.
    if (!(await page.$(".settings-page"))) await page.locator('[aria-label="Board menu"]').click();
    const settings = await page.waitForSelector(".settings-page", { timeout: 5000 }).catch((error) => {
      if (!(error instanceof TimeoutError)) throw error;
    });
    if (settings) return goToBoardSettingsPage(section);
  }
  throw new Error("the board settings did not open after 3 clicks on the board menu");
}

/** Goes to a page of the settings of the board that `target` shows. */
async function goToBoardSettingsPage(section, target = page) {
  const boardId = new URL(target.url()).pathname.split("/")[2];
  await goToSettingsPage(`/b/${boardId}/settings/${section}`, target);
}

/** Closes the board settings with the close button, back to the board. */
async function closeBoardSettings() {
  await page.waitForSelector(".settings-close");
  await page.click(".settings-close");
  await page.waitForSelector(".board-header");
}

/** Clicks a link of the settings sidebar; on a phone the sidebar is a menu that opens first. */
async function goToSettingsPage(path, target = page) {
  await target.waitForSelector(".settings-menu-toggle");
  const isMenu = await target.$eval(".settings-menu-toggle", (toggle) => getComputedStyle(toggle).display !== "none");
  if (isMenu) await target.click(".settings-menu-toggle");
  await target.click(`.settings-nav a[href="${path}"]`);
  await target.waitForFunction((path) => document.querySelector('.settings-nav [aria-current="page"]')?.getAttribute("href") === path, { timeout: 5000 }, path);
}

/** Opens a settings page from the avatar menu, then the sidebar. */
async function openSettingsPage(path, target = page) {
  await target.waitForSelector(".topbar .avatar-button");
  await target.click(".topbar .avatar-button");
  await clickText(".popover .menu-item", "Profile", target);
  await target.waitForSelector(".settings-page h1");
  if (path !== "/settings/profile") await goToSettingsPage(path, target);
}

/** Answers the in-app confirm dialog by the label of one of its buttons. */
async function answerConfirm(buttonText) {
  await page.waitForSelector(".confirm-dialog");
  await clickText(".confirm-dialog button", buttonText);
  await page.waitForSelector(".confirm-dialog", { hidden: true });
}

async function typeInto(selector, text) {
  await page.waitForSelector(selector);
  await page.type(selector, text);
}

/** Real mouse drag in small steps; @hello-pangea/dnd needs movement to start a drag. */
async function drag(from, to) {
  const source = await from.boundingBox();
  const target = await to.boundingBox();
  await page.mouse.move(source.x + source.width / 2, source.y + source.height / 2);
  await page.mouse.down();
  await page.mouse.move(source.x + source.width / 2 + 5, source.y + source.height / 2 + 5, { steps: 3 });
  await page.mouse.move(target.x + target.width / 2, target.y + target.height / 2, { steps: 15 });
  await sleep(300);
  await page.mouse.up();
  await sleep(500);
}

/** Picks a user in the admin Boards tab's user filter; Ines owns exactly one board. */
async function filterBoardsByUser(name, pickerShot) {
  await page.type('input[aria-label="Filter by user"]', "example");
  await page.waitForSelector(".user-filter-results");
  await shot(pickerShot);
  await page.keyboard.down("Control");
  await page.keyboard.press("a");
  await page.keyboard.up("Control");
  await page.keyboard.press("Backspace");
  await page.type('input[aria-label="Filter by user"]', name);
  await page.waitForSelector(".user-filter-results .menu-item");
  await page.keyboard.press("Enter");
  // Ines is in the team, so she is a member of all its boards; she owns one.
  const relation = await page.waitForSelector('.board-filters select:has(option[value="owner"])');
  await relation.select("owner");
  await page.waitForFunction(() => document.querySelectorAll(".admin-boards tbody tr").length === 1);
}

async function api(path) {
  return page.evaluate(async (path) => (await fetch(`/api${path}`)).json(), path);
}

async function apiSend(method, path, body, target = page) {
  return target.evaluate(
    async (method, path, body) => {
      const response = await fetch(`/api${path}`, {
        method,
        headers: { "X-Requested-With": "lanes", "Content-Type": "application/json" },
        body: JSON.stringify(body),
      });
      return response.status === 204 ? null : response.json();
    },
    method,
    path,
    body,
  );
}

/** Opens the import page from the Create menu and uploads the fixture export. */
async function openTrelloImport() {
  await page.waitForSelector(".topbar .button.primary");
  await clickText(".topbar button", "Create");
  await clickText(".popover .menu-item", "Import from Trello");
  const input = await page.waitForSelector(".import-drop input");
  await input.uploadFile(fixture);
  await page.waitForSelector(".import-members");
}

async function mapFirstTrelloMemberToErin() {
  const erinOption = await page.$$eval(".import-members tbody tr:first-child option", (options) => options.find((o) => o.textContent.includes("Erin E2E"))?.value);
  await page.select(".import-members tbody tr:first-child select", erinOption);
}

const FAKE_TRELLO_BOARDS = [
  { id: "65a000000000000000000001", name: "Website Relaunch", workspace_id: "w1", workspace_name: "Acme Marketing", last_activity: "2026-12-01T10:00:00Z", closed: false, imported_board_id: null },
  { id: "65a000000000000000000002", name: "Content calendar with a rather long name that has to wrap on phones", workspace_id: "w1", workspace_name: "Acme Marketing", last_activity: "2026-11-20T10:00:00Z", closed: false, imported_board_id: null },
  { id: "65a000000000000000000003", name: "Hiring 2025", workspace_id: "w1", workspace_name: "Acme Marketing", last_activity: "2025-06-01T10:00:00Z", closed: true, imported_board_id: null },
  { id: "65a000000000000000000004", name: "Roadmap", workspace_id: "w2", workspace_name: "Platform team", last_activity: "2026-12-10T10:00:00Z", closed: false, imported_board_id: "00000000-0000-4000-8000-000000000001" },
  { id: "65a000000000000000000005", name: "Groceries", workspace_id: null, workspace_name: null, last_activity: null, closed: false, imported_board_id: null },
];

/** An account import as the API shows it while it is queued or running, and when it ended with one failed board. */
const fakeImportView = (phase) => {
  const isEnded = phase === "done";
  const isQueued = phase === "queued";
  return {
    id: "00000000-0000-4000-8000-0000000000aa",
    status: isEnded ? "done_with_errors" : phase,
    queue_position: isQueued ? 2 : undefined,
    error: isEnded ? "1 of 3 boards could not be imported." : undefined,
    started_at: new Date().toISOString(),
    finished_at: isEnded ? new Date().toISOString() : null,
    cards_done: isQueued ? 0 : isEnded ? 31 : 12,
    files_done: isQueued ? 0 : isEnded ? 7 : 3,
    boards_total: 3,
    boards_done: isQueued ? 0 : isEnded ? 3 : 1,
    boards: [
      { trello_id: "65a000000000000000000001", team_id: null, name: "Website Relaunch", state: isQueued ? "pending" : "done", board_id: isQueued ? null : "00000000-0000-4000-8000-000000000002", cards: isQueued ? 0 : 12, files: isQueued ? 0 : 3, warnings: isQueued ? [] : ["Board \"Website Relaunch\": the photo background could not be copied; it is replaced by a gradient."] },
      { trello_id: "65a000000000000000000002", team_id: null, name: "Content calendar", state: isQueued ? "pending" : isEnded ? "done" : "running", board_id: isEnded ? "00000000-0000-4000-8000-000000000003" : null, cards: isEnded ? 19 : 0, files: isEnded ? 4 : 0, warnings: isEnded ? ["2 files are larger than the upload limit (25 MB) or than what this import or the server may still download, and stay links in the card descriptions."] : [] },
      isEnded
        ? { trello_id: "65a000000000000000000005", team_id: null, name: "Groceries", state: "failed", board_id: null, cards: 0, files: 0, warnings: [], error: "Could not read the board from Trello." }
        : { trello_id: "65a000000000000000000005", team_id: null, name: "Groceries", state: "pending", board_id: null, cards: 0, files: 0, warnings: [] },
    ],
  };
};

/**
 * Walks through the account import on a second page with the Trello endpoints mocked: the real
 * ones need the real Trello. Takes screenshots named after the label (light, dark or phone).
 */
async function trelloAccountScreens(label, viewport) {
  const mock = { account: { api_key: "", connected: false }, latest: null };
  const trelloPage = await browser.newPage();
  trelloPage.on("pageerror", (error) => problems.push(`pageerror (trello ${label}): ${error.message}`));
  trelloPage.on("console", (message) => {
    if (message.type() === "error" && !message.text().includes("401")) problems.push(`console (trello ${label}): ${message.text()}`);
  });
  await trelloPage.setViewport(viewport);
  await trelloPage.setRequestInterception(true);
  trelloPage.on("request", (request) => {
    const route = `${request.method()} ${new URL(request.url()).pathname}`;
    const respond = (body, status = 200) => request.respond({ status, contentType: "application/json", body: JSON.stringify(body) });
    if (route === "GET /api/import/trello/account") return respond(mock.account);
    if (route === "PUT /api/import/trello/connection") {
      mock.account = { api_key: "demokey", connected: true, trello_username: "erin", expires_at: new Date(Date.now() + 3600e3).toISOString() };
      return respond(mock.account);
    }
    if (route === "POST /api/import/trello/connect-state") return respond({ state: "e2estate" });
    if (request.url().startsWith("https://trello.com/")) return request.abort(); // no internet here; the address is checked below
    if (route === "GET /api/import/trello/boards") return respond(FAKE_TRELLO_BOARDS);
    if (route === "POST /api/import/trello/members") {
      return respond([
        { id: "65a0000000000000000000d1", full_name: "Erin E2E", username: "erin", suggestions: [] },
        { id: "65a0000000000000000000d2", full_name: "Carol Unmapped", username: "carol", suggestions: [] },
      ]);
    }
    if (route === "POST /api/import/trello/imports") {
      mock.latest = fakeImportView("running");
      return respond(mock.latest, 202);
    }
    if (route === "GET /api/import/trello/imports/latest") return respond(mock.latest);
    if (route.endsWith("/cancel")) return respond({ ...mock.latest, status: "cancelled" });
    if (route.startsWith("GET /api/import/trello/imports/")) return respond(mock.latest);
    return request.continue();
  });
  const shotOf = (name) => trelloPage.screenshot({ path: `${shotsDir}/${name}-${label}.png`, fullPage: false });

  await trelloPage.goto(`${baseUrl}/import/trello`);
  await trelloPage.waitForSelector(".trello-paste");
  if (await trelloPage.$(".chat-panel:not([hidden])")) await trelloPage.click('.chat-panel [aria-label="Close chat"]'); // it covers the page on phones
  await trelloPage.waitForSelector(".chat-panel", { hidden: true });
  await shotOf("06c-trello-connect-paste");
  mock.account = { api_key: "demokey", connected: false };
  await trelloPage.reload();
  await trelloPage.waitForSelector(".trello-account button.primary");
  await shotOf("06d-trello-connect-key");
  const authorizeRequest = trelloPage.waitForRequest((request) => request.url().startsWith("https://trello.com/"), { timeout: 5000 });
  await clickText(".trello-account button.primary", "Connect Trello account", trelloPage);
  const authorizeUrl = (await authorizeRequest).url();
  if (!authorizeUrl.startsWith("https://trello.com/1/authorize?") || !authorizeUrl.includes("expiration=1hour") || !authorizeUrl.includes("scope=read") || !authorizeUrl.includes("callback_method=fragment") || !authorizeUrl.includes("state%3De2estate")) {
    problems.push(`trello authorize url: ${authorizeUrl}`);
  }

  // Trello returns to the connect page with the token in the fragment; it must not stay in the address.
  await trelloPage.goto(`${baseUrl}/import/trello/connect?state=e2estate#token=secrettoken123`);
  await trelloPage.waitForSelector(".trello-connection");
  if (trelloPage.url().includes("secrettoken123") || trelloPage.url().includes("#")) problems.push(`token left in the address: ${trelloPage.url()}`);

  await trelloPage.waitForSelector(".trello-boards");
  await shotOf("06e-trello-boards");
  await clickText(".trello-account .button.primary", "Next: map the people", trelloPage);
  await trelloPage.waitForSelector(".import-members");
  await shotOf("06f-trello-mapping");
  await clickText(".trello-account .button.primary", "Import", trelloPage);
  await trelloPage.waitForSelector(".trello-progress");
  await shotOf("06g-trello-progress");
  mock.latest = fakeImportView("queued");
  await trelloPage.waitForFunction(() => document.querySelector(".trello-progress")?.textContent.includes("Waiting for its turn"), { timeout: 10000 });
  await shotOf("06g2-trello-queued");
  mock.latest = fakeImportView("done");
  await trelloPage.waitForFunction(() => document.querySelector(".trello-progress")?.textContent.includes("Import finished"), { timeout: 10000 });
  await shotOf("06h-trello-done");
  await trelloPage.close();
  // Closing a tab does not say which one comes to the front, and Chrome holds back what a
  // background tab renders, so the next steps would wait for a board that is never painted.
  await page.bringToFront();
}

/** Waits until the worker's saved data does (or does not) hold the path, or any entry when path is null. */
async function waitForSavedData(isSaved, path) {
  await page.waitForFunction(
    async (path, isSaved) => {
      const hasCache = (await caches.keys()).includes("lanes-data");
      const keys = hasCache ? (await (await caches.open("lanes-data")).keys()).map((request) => new URL(request.url).pathname) : [];
      return (path ? keys.includes(path) : keys.length > 0) === isSaved;
    },
    { timeout: 10000 },
    path,
    isSaved,
  );
}

let workerSession = null;

/**
 * Cuts or restores the connection of the page and of its service worker; puppeteer's
 * setOfflineMode only reaches the page, and the worker would still fetch from the network.
 */
async function setOffline(isOffline) {
  if (isOffline) isConnectionCut = true;
  await page.setOfflineMode(isOffline);
  // The worker's emulation lasts as long as the session is attached.
  await workerSession?.detach().catch(() => {});
  workerSession = null;
  if (!isOffline) {
    isConnectionCut = false;
    connectionRestoredAt = Date.now();
    return;
  }
  const workerTarget = browser.targets().find((target) => target.type() === "service_worker");
  workerSession = await workerTarget.createCDPSession();
  await workerSession.send("Network.enable");
  await workerSession.send("Network.emulateNetworkConditions", { offline: true, latency: 0, downloadThroughput: -1, uploadThroughput: -1 });
}

try {
  step("web app manifest and icons");
  await page.goto(`${baseUrl}/register`);
  const manifestUrl = await page.$eval('link[rel="manifest"]', (link) => link.href);
  const manifestResponse = await fetch(manifestUrl);
  const manifest = await manifestResponse.json();
  if (manifest.name !== "Lanes" || manifest.display !== "standalone" || manifest.start_url !== "/") {
    problems.push(`manifest fields: ${JSON.stringify(manifest)}`);
  }
  const expectedIcons = [["192x192", "any"], ["512x512", "any"], ["512x512", "maskable"]];
  for (const [sizes, purpose] of expectedIcons) {
    const icon = manifest.icons.find((candidate) => candidate.sizes === sizes && candidate.purpose === purpose);
    if (!icon) {
      problems.push(`manifest has no ${sizes} ${purpose} icon`);
      continue;
    }
    const response = await fetch(new URL(icon.src, manifestUrl));
    const png = Buffer.from(await response.arrayBuffer());
    const [width, height] = sizes.split("x").map(Number);
    if (response.status !== 200 || png.readUInt32BE(16) !== width || png.readUInt32BE(20) !== height) {
      problems.push(`icon ${icon.src}: status ${response.status}, not ${sizes}`);
    }
  }
  const appleIconStatus = await page.$eval('link[rel="apple-touch-icon"]', (link) => fetch(link.href).then((response) => response.status));
  if (appleIconStatus !== 200) problems.push(`apple-touch-icon: status ${appleIconStatus}`);

  step("service worker: shell offline, API never from the cache");
  await page.evaluate(() => navigator.serviceWorker.ready);
  // The first page load is controlled once the worker has claimed it.
  await page.waitForFunction(() => navigator.serviceWorker.controller);
  const fetchStatus = (path) => page.evaluate((path) => fetch(path).then((response) => response.status, () => "network error"), path);
  const meStatusOnline = await fetchStatus("/api/me");
  await setOffline(true);
  const apiStatusOffline = await fetchStatus("/api/me");
  if (apiStatusOffline !== "network error") problems.push(`offline /api/me answered ${apiStatusOffline} (online ${meStatusOnline}): served from a cache`);
  await page.goto(`${baseUrl}/login`);
  await page.waitForSelector('input[type="email"]');
  await page.waitForSelector("html[data-offline]", { timeout: 10000 });
  await shot("00a-offline-shell");
  // Every page of the app gets the shell, not only the login page (the workspace cards page once did not).
  await page.goto(`${baseUrl}/cards`);
  await page.waitForSelector("html[data-offline]", { timeout: 10000 });
  await setOffline(false);
  // Coming back online reloads the page.
  await page.waitForFunction(() => !document.documentElement.hasAttribute("data-offline"), { timeout: 20000 });

  step("login page with the configured providers");
  await page.goto(`${baseUrl}/login`);
  await page.waitForSelector(".provider-row");
  const providerLabels = await page.$$eval(".provider-row a", (links) => links.map((link) => link.getAttribute("aria-label")));
  const wantedLabels = ["Sign in with Corporate SSO", "Sign in with Google", "Sign in with GitHub"];
  if (JSON.stringify(providerLabels) !== JSON.stringify(wantedLabels)) problems.push(`login page buttons: ${JSON.stringify(providerLabels)}`);
  if (!(await page.$(".auth-divider"))) problems.push("login page: no divider between the provider buttons and the form");
  await shot("00b-login-providers-light");
  await page.emulateMediaFeatures([{ name: "prefers-color-scheme", value: "dark" }]);
  await sleep(300);
  await shot("00b-login-providers-dark");
  await page.emulateMediaFeatures([{ name: "prefers-color-scheme", value: "light" }]);
  await page.setViewport({ width: 390, height: 780, isMobile: true, hasTouch: true });
  await sleep(300);
  await shot("00b-login-providers-phone");
  await page.setViewport({ width: 1280, height: 800 });
  await page.waitForSelector(".provider-row");

  step("register");
  await page.goto(`${baseUrl}/register`);
  await typeInto('input[autocomplete="name"]', "Erin E2E");
  await typeInto('input[type="email"]', email);
  await typeInto('input[type="password"]', "correct horse battery");
  await shot("00-register");
  await page.click("button.primary");
  await page.waitForSelector(".topbar .avatar");

  step("login page after a logout is the same as a fresh one: provider buttons, links, text");
  const loggedOut = await browser.createBrowserContext();
  const loggedOutPage = await loggedOut.newPage();
  await loggedOutPage.goto(`${baseUrl}/login`);
  await loggedOutPage.type('input[type="email"]', email);
  await loggedOutPage.type('input[type="password"]', "correct horse battery");
  await loggedOutPage.click("button.primary");
  await loggedOutPage.waitForSelector(".topbar .avatar-button");
  await loggedOutPage.evaluate(() => navigator.serviceWorker.ready);
  // The logout request is held until the login page has shown, so that the page reads the registration info while the logout is pending
  // (the page's fetch is wrapped: the service worker's own requests are out of reach of the request interception). The wrapper also
  // records what the registration reads ask of the cookie, which the browser adds only after any interception.
  await loggedOutPage.evaluate(() => {
    const originalFetch = window.fetch;
    window.registrationCredentials = [];
    window.isLogoutHeld = false;
    window.releaseLogout = () => {};
    window.fetch = (input, init) => {
      const url = String(input);
      if (url.endsWith("/api/auth/registration")) window.registrationCredentials.push(init?.credentials);
      if (!url.endsWith("/api/auth/logout")) return originalFetch(input, init);
      window.isLogoutHeld = true;
      return new Promise((resolve) => (window.releaseLogout = () => resolve(originalFetch(input, init))));
    };
  });
  await loggedOutPage.click(".topbar .avatar-button");
  await clickText(".popover .menu-item", "Log out", loggedOutPage);
  await loggedOutPage.waitForSelector('input[type="email"]');
  await loggedOutPage.waitForFunction(() => window.isLogoutHeld);
  const loginPageOf = (target) => target.$eval(".auth-card", (card) => ({ text: card.innerText, links: [...card.querySelectorAll("a")].map((link) => `${link.textContent}|${link.getAttribute("href")}`) }));
  // The provider buttons arrive after the page shows, so wait for them (a fresh visit gets them too).
  await loggedOutPage.waitForSelector(".provider-row", { timeout: 5000 }).catch(() => problems.push("login page while the logout is pending: no provider buttons"));
  // The read is public: it must not carry the session of the user who is logging out (the server would count it as activity).
  const registrationCredentials = await loggedOutPage.evaluate(() => window.registrationCredentials);
  if (registrationCredentials.length === 0 || registrationCredentials.some((mode) => mode !== "omit")) problems.push(`registration read while the logout is pending: credentials ${JSON.stringify(registrationCredentials)}`);
  // Not through the app: a request that asks for the cookie and a query is answered by the worker's own canonical read, while anything authenticated is refused.
  const rawAnswers = await loggedOutPage.evaluate(async () => {
    const registration = await fetch("/api/auth/registration?raw=1", { credentials: "same-origin" });
    const me = await fetch("/api/me", { credentials: "same-origin" });
    return { registration: registration.status, providers: (await registration.json()).login_providers?.length, me: me.status };
  });
  if (rawAnswers.registration !== 200 || rawAnswers.providers !== 3 || rawAnswers.me !== 401) problems.push(`raw reads while the logout is pending: ${JSON.stringify(rawAnswers)}`);
  await loggedOutPage.evaluate(() => window.releaseLogout());
  await loggedOutPage.waitForFunction(() => localStorage.getItem("lanes-pending-logout") === null, { timeout: 10000 });
  const afterLogout = await loginPageOf(loggedOutPage);
  await loggedOutPage.screenshot({ path: `${shotsDir}/00c-login-after-logout.png` });
  const freshVisit = await (await browser.createBrowserContext()).newPage();
  await freshVisit.goto(`${baseUrl}/login`);
  await freshVisit.waitForSelector(".provider-row");
  const freshLogin = await loginPageOf(freshVisit);
  await freshVisit.screenshot({ path: `${shotsDir}/00c-login-fresh.png` });
  if (JSON.stringify(afterLogout) !== JSON.stringify(freshLogin)) problems.push(`login page after logout differs from a fresh one: ${JSON.stringify(afterLogout)} vs ${JSON.stringify(freshLogin)}`);
  await loggedOut.close();
  await freshVisit.browserContext().close();

  step("create team");
  await clickText(".topbar button", "Create");
  await clickText(".popover .menu-item", "Create team");
  await typeInto('.dialog input', "Platform");
  await page.click(".dialog button.primary");
  await page.waitForSelector(".tile-create");
  await shot("01-team");

  step("create board in the team");
  await clickText(".tile-create", "Create new board");
  await typeInto('.dialog input[required]', "Sprint board");
  await page.click(".dialog .swatch:nth-child(11)");
  await page.click(".dialog button.primary");
  await page.waitForSelector(".board-page");

  step("add lists and cards");
  for (const title of ["To do", "Doing", "Done"]) {
    if (title === "To do") await clickText(".composer-open", "Add a list");
    await typeInto(".add-list .composer-input", title);
    await page.keyboard.press("Enter");
    await sleep(300);
  }
  await page.keyboard.press("Escape");
  const cardTitles = ["Write the spec", "Build the thing", "Ship it"];
  for (const title of cardTitles) {
    if (!(await page.$(".list-footer .composer-input"))) await clickText(".list-footer .composer-open", "Add a card");
    await page.type(".list-footer .composer-input", title);
    await page.keyboard.press("Enter");
    await sleep(300);
  }
  await page.keyboard.press("Escape");
  await shot("02-board");

  step("drag a card to another list");
  const firstCard = await page.$(".card-front");
  const secondList = (await page.$$(".list-cards"))[1];
  await drag(firstCard, secondList);
  const view = await api(`/boards/${page.url().split("/b/")[1].split("/")[0]}`);
  const moved = view.cards.find((card) => card.title === "Write the spec");
  const doingList = view.lists.find((list) => list.title === "Doing");
  if (moved.list_id !== doingList.id) problems.push("drag: card was not moved to the second list on the server");
  await shot("03-after-drag");

  step("open the card detail");
  await page.click(".card-front");
  await page.waitForSelector(".card-dialog");
  if (!page.url().includes("/c/")) problems.push("card dialog did not change the URL");

  step("edit description, labels, members, dates and cover");
  await page.click(".description-placeholder");
  await page.type(".card-dialog textarea", "Some **bold** text\n\n- one\n- two");
  await clickText(".card-dialog .segmented button", "Preview");
  if (!(await page.$(".description-preview strong"))) problems.push("description preview did not render Markdown");
  step("Ctrl+Enter saves the description");
  await clickText(".card-dialog .segmented button", "Write");
  await page.focus('.card-dialog textarea[aria-label="Description"]');
  await page.keyboard.down("Control");
  await page.keyboard.press("Enter");
  await page.keyboard.up("Control");
  await page.waitForSelector(".card-dialog .description-view strong");
  await sleep(300);
  await clickText(".quick-action", "Labels");
  await page.click(".popover .label-row:nth-child(1) input");
  await page.click(".popover .label-row:nth-child(4) input");
  await page.keyboard.press("Escape");
  await clickText(".quick-action", "Members");
  await page.click(".popover .picker-row input");
  await page.keyboard.press("Escape");
  await clickText(".quick-action", "Dates");
  await page.$eval('.popover label:nth-child(2) input', (input) => {
    const setter = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value").set;
    setter.call(input, new Date(Date.now() + 3600_000 * 5).toISOString().slice(0, 16));
    input.dispatchEvent(new Event("input", { bubbles: true }));
  });
  await sleep(400);
  await page.keyboard.press("Escape");
  await clickText(".quick-action", "Cover");
  await page.click('.popover [aria-label="Cover blue"]');
  await sleep(300);

  step("checklist and comment");
  await clickText(".quick-action", "Checklist");
  await page.click(".popover button.primary");
  await page.waitForSelector(".checklist");
  for (const item of ["Draft", "Review"]) {
    if (!(await page.$(".checklist .composer-input"))) await clickText(".checklist .composer-open", "Add an item");
    await page.type(".checklist .composer-input", item);
    await page.keyboard.press("Enter");
    await sleep(300);
  }
  await page.keyboard.press("Escape");
  await page.click(".checklist-item input");
  await page.type('.card-dialog textarea[aria-label="Write a comment"]', "Looks *good* to me");
  step("Ctrl+Enter saves the comment");
  await page.keyboard.down("Control");
  await page.keyboard.press("Enter");
  await page.keyboard.up("Control");
  await page.waitForSelector(".comment");
  await sleep(300);
  await shot("04-card-light");

  step("card activity: the feed lists the changes next to the comment, and can show only comments");
  await page.waitForSelector(".card-dialog .activity-entry");
  await page.click(".activity-filter input");
  await page.waitForFunction(() => !document.querySelector(".card-dialog .activity-entry") && document.querySelector(".card-dialog .comment"));
  await page.click(".activity-filter input");
  await page.waitForSelector(".card-dialog .activity-entry");

  step("attachments: upload an image, make it cover, upload and download a text file");
  const photoPath = `${shotsDir}/e2e-photo.png`;
  const photoBase64 = await page.evaluate(() => {
    const canvas = document.createElement("canvas");
    canvas.width = 320;
    canvas.height = 200;
    const context = canvas.getContext("2d");
    const gradient = context.createLinearGradient(0, 0, 320, 200);
    gradient.addColorStop(0, "#f9a03f");
    gradient.addColorStop(1, "#8e44ad");
    context.fillStyle = gradient;
    context.fillRect(0, 0, 320, 200);
    return canvas.toDataURL("image/png").split(",")[1];
  });
  writeFileSync(photoPath, Buffer.from(photoBase64, "base64"));
  const notesPath = `${shotsDir}/e2e-notes.txt`;
  writeFileSync(notesPath, "plain notes\n");
  await (await page.$('input[aria-label="Upload attachments"]')).uploadFile(photoPath);
  await page.waitForSelector(".attachment-row img");
  await clickText(".attachment-row button", "Make cover");
  await page.waitForSelector(".card-dialog-cover-image");
  await (await page.$('input[aria-label="Upload attachments"]')).uploadFile(notesPath);
  await page.waitForFunction(() => document.querySelectorAll("a.attachment-name").length === 2);
  const notes = await page.evaluate(async () => {
    const link = [...document.querySelectorAll("a.attachment-name")].find((a) => a.textContent === "e2e-notes.txt");
    const response = await fetch(link.href);
    return { disposition: response.headers.get("content-disposition"), body: await response.text() };
  });
  if (!notes.disposition?.startsWith("attachment") || notes.body !== "plain notes\n") problems.push(`text attachment download: ${JSON.stringify(notes)}`);
  await shot("04a-card-attachments");

  /** Drops a small text file on the textarea like the browser does (dragover on the dialog, dragover and drop on the field) and says whether the dialog's drop outline stayed. */
  const dropTextFile = (textareaSelector, filename) =>
    page.evaluate(
      (textareaSelector, filename) => {
        const textarea = document.querySelector(textareaSelector);
        const data = new DataTransfer();
        data.items.add(new File(["dropped\n"], filename, { type: "text/plain" }));
        const send = (target, type) => target.dispatchEvent(new DragEvent(type, { dataTransfer: data, bubbles: true, cancelable: true }));
        send(document.querySelector(".card-dialog-body"), "dragover");
        send(textarea, "dragover");
        send(textarea, "drop");
        return document.querySelector(".card-dialog-body").classList.contains("dragging-files");
      },
      textareaSelector,
      filename,
    );

  step("pasting an image into the description attaches it and writes the reference");
  await page.click(".description-view");
  await page.waitForSelector('.card-dialog textarea[aria-label="Description"]');
  await page.evaluate((base64) => {
    const textarea = document.querySelector('.card-dialog textarea[aria-label="Description"]');
    textarea.focus();
    textarea.setSelectionRange(textarea.value.length, textarea.value.length);
    const data = new DataTransfer();
    data.items.add(new File([Uint8Array.from(atob(base64), (c) => c.charCodeAt(0))], "pasted.png", { type: "image/png" }));
    textarea.dispatchEvent(new ClipboardEvent("paste", { clipboardData: data, bubbles: true, cancelable: true }));
  }, photoBase64);
  await page.waitForFunction(() => document.querySelector('.card-dialog textarea[aria-label="Description"]').value.includes("![pasted.png](/api/attachments/"));
  step("dropping a file on the description attaches it once and clears the drop outline");
  if (await dropTextFile('.card-dialog textarea[aria-label="Description"]', "dropped-description.txt")) problems.push("the drop outline stays after dropping on the description");
  await page.waitForFunction(() => document.querySelector('.card-dialog textarea[aria-label="Description"]').value.includes("[dropped-description.txt](/api/attachments/"));
  await page.keyboard.down("Control");
  await page.keyboard.press("Enter");
  await page.keyboard.up("Control");
  await page.waitForSelector(".card-dialog .description-view img");
  await page.waitForFunction(() => document.querySelectorAll("a.attachment-name").length === 4);

  step("a file attached to a comment is shown in the comment, not in the card's attachments, and goes with the comment");
  if (await dropTextFile('.card-dialog textarea[aria-label="Write a comment"]', "dropped-comment.txt")) problems.push("the drop outline stays after dropping on a comment box");
  await page.waitForFunction(() => document.querySelector('.card-dialog textarea[aria-label="Write a comment"]').value.includes("[dropped-comment.txt](/api/attachments/"));
  await (await page.$('input[aria-label="Attach files to the comment"]')).uploadFile(photoPath);
  await page.waitForFunction(() => document.querySelector('.card-dialog textarea[aria-label="Write a comment"]').value.includes("![e2e-photo.png](/api/attachments/"));
  // Without the reference in the text, the comment shows the file under its body.
  await page.focus('.card-dialog textarea[aria-label="Write a comment"]');
  await page.keyboard.down("Control");
  await page.keyboard.press("a");
  await page.keyboard.up("Control");
  await page.keyboard.type("Photo of the plan");
  await page.keyboard.down("Control");
  await page.keyboard.press("Enter");
  await page.keyboard.up("Control");
  await page.waitForSelector(".card-dialog .comment .comment-file img");
  const commentFileUrl = await page.$eval(".card-dialog .comment .comment-file img", (img) => img.src);
  if ((await page.$$("a.attachment-name")).length !== 4) problems.push("a comment's file is listed with the card's attachments");
  await shot("04b-comment-attachment");
  await clickText(".card-dialog .comment-actions button", "Delete");
  await answerConfirm("Delete comment");
  await page.waitForFunction(() => !document.querySelector(".card-dialog .comment .comment-file"));
  expectedStatus.push("404");
  const fileStatus = await page.evaluate(async (url) => (await fetch(url)).status, commentFileUrl);
  await sleep(300);
  expectedStatus.pop();
  if (fileStatus !== 404) problems.push(`the file of a deleted comment is still served: ${fileStatus}`);

  step("close the dialog and check the card front");
  await page.keyboard.press("Escape");
  await page.waitForSelector(".card-dialog", { hidden: true });
  const front = await page.$eval(".card-front", (el) => el.textContent);
  if (!front.includes("1/2")) problems.push(`card front misses the checklist badge: "${front}"`);
  if (!front.includes("2")) problems.push(`card front misses the attachment count: "${front}"`);
  if (!(await page.$(".card-front .card-cover-image"))) problems.push("card front does not show the cover image");
  await shot("05-board-with-badges");

  step("offline: the saved board and card can be read, nothing can be changed, nothing is sent");
  const savedBoardUrl = page.url();
  const savedBoardPath = `/api/boards/${savedBoardUrl.split("/b/")[1].split(/[/?]/)[0]}`;
  // In a browser tab nothing is saved unless the user chooses so.
  await page.goto(savedBoardUrl);
  await page.waitForSelector(".card-front");
  await sleep(1000);
  await waitForSavedData(false, null);
  await page.evaluate(() => localStorage.setItem("lanes-offline-saving", "on"));
  // The first load tells the worker to save, the second one is saved.
  await page.reload();
  await page.waitForSelector(".card-front");
  await sleep(500);
  await page.reload();
  await page.waitForSelector(".card-front");
  await page.click(".card-front");
  await page.waitForSelector(".card-dialog .inline-edit.editable");
  const savedTitle = await page.$eval(".card-dialog .inline-edit", (el) => el.textContent);
  await page.keyboard.press("Escape");
  await waitForSavedData(true, savedBoardPath);
  const writesWhileOffline = [];
  page.on("request", (request) => request.method() !== "GET" && request.url().includes("/api/") && writesWhileOffline.push(request.url()));
  await setOffline(true);
  await page.reload();
  await page.waitForSelector(".card-front");
  await page.waitForSelector(".connection-pill", { timeout: 10000 });
  if (await page.$(".composer-open")) problems.push("offline: the board still offers to add lists or cards");
  await shot("05h-offline-board-light");
  await page.evaluate(() => (document.documentElement.dataset.theme = "dark"));
  await shot("05h-offline-board-dark");
  await page.setViewport({ width: 390, height: 780, isMobile: true, hasTouch: true });
  await shot("05h-offline-board-phone");
  // On a phone the archive button sits above the chat launcher, so both stay clickable.
  const coveredOnPhone = await page.evaluate(() =>
    [".chat-rail-button", ".archive-button"].filter((selector) => {
      const element = document.querySelector(selector);
      if (!element) return false;
      const box = element.getBoundingClientRect();
      return !element.contains(document.elementFromPoint(box.x + box.width / 2, box.y + box.height / 2));
    }),
  );
  if (coveredOnPhone.length) problems.push(`phone board: covered buttons ${coveredOnPhone.join(", ")}`);
  await page.setViewport({ width: 1280, height: 800 });
  await page.evaluate(() => (document.documentElement.dataset.theme = "light"));
  // Leaving the phone emulation reloads the page.
  await page.waitForSelector(".card-front");
  await sleep(500);
  await page.click(".card-front");
  await page.waitForSelector(".card-dialog");
  if ((await page.$eval(".card-dialog .inline-edit", (el) => el.textContent)) !== savedTitle) problems.push("offline: the card does not show its saved title");
  if (await page.$(".card-dialog .inline-edit.editable, .card-dialog textarea")) problems.push("offline: the card dialog still offers editing");
  await shot("05h-offline-card");
  await page.keyboard.press("Escape");
  await setOffline(false);
  await page.waitForFunction(() => !document.querySelector(".connection-pill"), { timeout: 20000 });
  await page.waitForSelector(".card-front");
  await page.waitForFunction(() => !document.querySelector(".live-status"), { timeout: 10000 });
  if (writesWhileOffline.length) problems.push(`offline: writes were sent: ${writesWhileOffline.join(", ")}`);

  step("saved data is cleared by a revoked board, a 401, another user and the switch");
  const fetchApiStatus = (path) => page.evaluate((path) => fetch(path).then((response) => response.status), path);
  // A first load may be met by the worker still holding another user, which it then drops: what a later load reads is saved.
  const openAndSave = async (url, path) => {
    await page.goto(url);
    await page.waitForSelector('[aria-label="Board menu"]');
    await sleep(800);
    await page.reload();
    await page.waitForSelector('[aria-label="Board menu"]');
    await waitForSavedData(true, path);
  };
  const doomed = await apiSend("POST", "/boards", { title: "Doomed", visibility: "members" });
  await openAndSave(`${baseUrl}/b/${doomed.id}`, `/api/boards/${doomed.id}`);
  await apiSend("DELETE", `/boards/${doomed.id}`);
  expectedStatus.push("404");
  if ((await fetchApiStatus(`/api/boards/${doomed.id}`)) !== 404) problems.push("the deleted board still answers");
  expectedStatus.pop();
  await waitForSavedData(false, `/api/boards/${doomed.id}`);
  await waitForSavedData(false, savedBoardPath);

  await openAndSave(savedBoardUrl, savedBoardPath);
  const sessionCookies = await page.cookies();
  await page.deleteCookie(...sessionCookies);
  if ((await fetchApiStatus("/api/boards")) !== 401) problems.push("without the session cookie the API does not answer 401");
  await waitForSavedData(false, null);
  await page.setCookie(...sessionCookies);

  await openAndSave(savedBoardUrl, savedBoardPath);
  await apiSend("POST", "/auth/register", { email: `other-${unique}@example.com`, name: "Other", password: "correct horse battery" });
  await page.goto(`${baseUrl}/`);
  await page.waitForSelector(".topbar .avatar");
  await waitForSavedData(false, savedBoardPath);
  await page.deleteCookie(...(await page.cookies()));
  await page.setCookie(...sessionCookies);

  await openAndSave(savedBoardUrl, savedBoardPath);
  await openSettingsPage("/settings/preferences");
  await clickText(".settings-page label", "Keep boards for offline reading");
  await waitForSavedData(false, null);
  if ((await page.evaluate(() => localStorage.getItem("lanes-offline-saving"))) !== "off") problems.push("the offline reading switch did not turn off");
  await page.goto(savedBoardUrl);
  await page.waitForSelector(".card-front");

  step("saved boards lost while offline are dropped when the app is back online, and live when the board is open");
  const grantor = await browser.createBrowserContext();
  const grantorPage = await grantor.newPage();
  grantorPage.on("pageerror", (error) => problems.push(`grantor pageerror: ${error.message}`));
  await grantorPage.goto(`${baseUrl}/register`);
  await apiSend("POST", "/auth/register", { email: `away-${unique}@example.com`, name: "Away", password: "correct horse battery" }, grantorPage);
  const myId = (await apiSend("GET", "/me")).id;
  // A board of the other user with a card, shared with me as a viewer.
  const shareBoard = async (title) => {
    const shared = await apiSend("POST", "/boards", { title, visibility: "members" }, grantorPage);
    const sharedList = await apiSend("POST", `/boards/${shared.id}/lists`, { title: "Todo" }, grantorPage);
    const sharedCard = await apiSend("POST", `/lists/${sharedList.id}/cards`, { title: `Card of ${title}` }, grantorPage);
    await apiSend("POST", `/boards/${shared.id}/members`, { user_id: myId, role: "viewer" }, grantorPage);
    return { url: `${baseUrl}/b/${shared.id}`, boardId: shared.id, boardPath: `/api/boards/${shared.id}`, cardPath: `/api/cards/${sharedCard.id}` };
  };
  const saveWithItsCard = async (shared) => {
    await openAndSave(shared.url, shared.boardPath);
    await page.click(".card-front");
    await page.waitForSelector(".card-dialog");
    await waitForSavedData(true, shared.cardPath);
    await page.keyboard.press("Escape");
  };
  await page.evaluate(() => localStorage.setItem("lanes-offline-saving", "on"));
  const lostWhileOffline = await shareBoard("Lost while offline");
  const kept = await shareBoard("Still shared");
  await saveWithItsCard(lostWhileOffline);
  await saveWithItsCard(kept);

  await setOffline(true);
  await apiSend("DELETE", `/boards/${lostWhileOffline.boardId}/members/${myId}`, undefined, grantorPage);
  await setOffline(false);
  await page.goto(`${baseUrl}/`);
  await page.waitForSelector(".topbar .avatar");
  await waitForSavedData(false, lostWhileOffline.boardPath);
  await waitForSavedData(false, lostWhileOffline.cardPath);
  // Only that board goes, not everything the device saved.
  await waitForSavedData(true, kept.boardPath);
  await waitForSavedData(true, kept.cardPath);

  // The live path: the board is open when access ends.
  expectedStatus.push("404");
  await page.goto(kept.url);
  await page.waitForSelector(".card-front");
  await page.waitForSelector(".live-status", { hidden: true });
  await apiSend("DELETE", `/boards/${kept.boardId}/members/${myId}`, undefined, grantorPage);
  await page.waitForSelector(".card-front", { hidden: true, timeout: 10000 });
  await waitForSavedData(false, kept.boardPath);
  await waitForSavedData(false, kept.cardPath);
  expectedStatus.pop();
  await grantor.close();
  await page.evaluate(() => localStorage.setItem("lanes-offline-saving", "off"));
  await page.goto(savedBoardUrl);
  await page.waitForSelector(".card-front");

  step("avatar: upload in the profile, see it in the top bar and on the card, remove it");
  const avatarImage = (selector) => page.$eval(`${selector} img`, (img) => img.complete && img.naturalWidth > 0).catch(() => false);
  // A picture that is still loading right after the reload is not a failure.
  const avatarImageLoads = (selector) =>
    page.waitForFunction((selector) => { const img = document.querySelector(`${selector} img`); return img?.complete && img.naturalWidth > 0; }, { timeout: 5000 }, selector).then(() => true, () => false);
  await openSettingsPage("/settings/profile");
  await page.waitForSelector('input[aria-label="Avatar picture"]', { hidden: true });
  await (await page.$('input[aria-label="Avatar picture"]')).uploadFile(photoPath);
  // The preview of an upload is a blob: URL, which the policy must allow (it is gone again when the upload is done).
  const isBlobImageAllowed = await page.evaluate(() => new Promise((resolve) => {
    const img = new Image();
    img.onload = () => resolve(true);
    img.onerror = () => resolve(false);
    img.src = URL.createObjectURL(new Blob(["<svg xmlns='http://www.w3.org/2000/svg' width='1' height='1'/>"], { type: "image/svg+xml" }));
  }));
  if (!isBlobImageAllowed) problems.push("avatar: an image from a blob: URL does not load (content security policy)");
  // "Remove" is only offered once the upload is done.
  await page.waitForFunction(() => [...document.querySelectorAll(".settings-page button")].some((button) => button.textContent === "Remove"));
  // Back leads to the board; the board view loads the members once, like their names and colours: a reload shows the change.
  await page.goBack();
  await page.reload();
  await page.waitForSelector(".card-front .card-members .avatar");
  if (!(await avatarImageLoads(".topbar .avatar"))) problems.push("avatar: the top bar does not show the uploaded picture");
  if (!(await avatarImageLoads(".card-front .card-members .avatar"))) problems.push("avatar: the card front does not show the member's picture");
  await shot("05-avatar-board-light");
  await page.emulateMediaFeatures([{ name: "prefers-color-scheme", value: "dark" }]);
  await sleep(300);
  await shot("05-avatar-board-dark");
  await page.emulateMediaFeatures([{ name: "prefers-color-scheme", value: "light" }]);
  await page.setViewport({ width: 390, height: 780, isMobile: true, hasTouch: true });
  await sleep(300);
  await shot("05-avatar-board-phone");
  await page.setViewport({ width: 1280, height: 800 });
  // Leaving the phone emulation reloads the page.
  await page.waitForSelector(".topbar .avatar-button");
  await openSettingsPage("/settings/profile");
  await shot("05-avatar-profile-light");
  await clickText(".settings-page button", "Remove");
  await page.waitForFunction(() => !document.querySelector(".settings-page .avatar img"));
  await page.goBack();
  await page.reload();
  await page.waitForSelector(".card-front .card-members .avatar");
  if (await avatarImage(".topbar .avatar")) problems.push("avatar: the top bar still shows the picture after removing it");
  if (await avatarImage(".card-front .card-members .avatar")) problems.push("avatar: the card front still shows the picture after removing it");

  step("linked accounts: the profile offers Link for each provider with its mark, and a refused provider login leads there");
  const boardPageUrl = page.url();
  await openSettingsPage("/settings/profile");
  await page.waitForSelector("#linked-accounts");
  const linkRows = await page.$$eval("#linked-accounts .linked-account", (rows) =>
    rows.map((row) => ({ provider: row.dataset.provider, hasIcon: !!row.querySelector("svg.provider-icon"), button: row.querySelector("button")?.getAttribute("aria-label") })),
  );
  const wantedRows = [
    { provider: "oidc", hasIcon: true, button: "Link Corporate SSO" },
    { provider: "google", hasIcon: true, button: "Link Google" },
    { provider: "github", hasIcon: true, button: "Link GitHub" },
  ];
  if (JSON.stringify(linkRows) !== JSON.stringify(wantedRows)) problems.push(`linked accounts: ${JSON.stringify(linkRows)}`);
  await shot("05-linked-accounts");
  const linkContext = await browser.createBrowserContext();
  const linkPage = await linkContext.newPage();
  await linkPage.goto(`${baseUrl}/login?oidc_error=link_required&oidc_provider=google`);
  await linkPage.waitForSelector(".form-error");
  const linkMessage = await linkPage.$eval(".form-error", (el) => el.textContent);
  if (!linkMessage.includes("link Google in your profile")) problems.push(`link_required message: ${linkMessage}`);
  await linkPage.type('input[type="email"]', email);
  await linkPage.type('input[type="password"]', "correct horse battery");
  await linkPage.click("button.primary");
  await linkPage.waitForSelector(".linked-account.highlighted");
  if ((await linkPage.$eval(".linked-account.highlighted", (row) => row.textContent)) !== "GoogleLink") problems.push("the highlighted row is not the Google one");
  await linkPage.screenshot({ path: `${shotsDir}/05-linked-accounts-highlight-light.png` });
  await linkPage.emulateMediaFeatures([{ name: "prefers-color-scheme", value: "dark" }]);
  await sleep(300);
  await linkPage.screenshot({ path: `${shotsDir}/05-linked-accounts-highlight-dark.png` });
  await linkPage.setViewport({ width: 390, height: 780, isMobile: true, hasTouch: true });
  await sleep(300);
  await linkPage.screenshot({ path: `${shotsDir}/05-linked-accounts-highlight-phone.png` });
  if (!linkPage.url().endsWith("/settings/profile?link=google#linked-accounts")) problems.push(`after the password login: ${linkPage.url()}`);
  await linkContext.close();
  await page.goto(boardPageUrl);
  await page.waitForSelector(".card-front");

  step("sign out everywhere: the profile button asks for the password and ends the session of a second browser too");
  const leaverContext = await browser.createBrowserContext();
  const leaverPage = await leaverContext.newPage();
  leaverPage.on("pageerror", (error) => problems.push(`leaver pageerror: ${error.message}`));
  await leaverPage.goto(`${baseUrl}/register`);
  const leaver = { email: `leaver-${unique}@example.com`, name: "Leaver", password: "correct horse battery" };
  await apiSend("POST", "/auth/register", leaver, leaverPage);
  const secondDeviceContext = await browser.createBrowserContext();
  const secondDevicePage = await secondDeviceContext.newPage();
  secondDevicePage.on("pageerror", (error) => problems.push(`second device pageerror: ${error.message}`));
  await secondDevicePage.goto(`${baseUrl}/login`);
  await apiSend("POST", "/auth/login", { email: leaver.email, password: leaver.password }, secondDevicePage);
  await secondDevicePage.goto(`${baseUrl}/`);
  await secondDevicePage.waitForSelector(".topbar .avatar-button");
  await leaverPage.goto(`${baseUrl}/`);
  await openSettingsPage("/settings/profile", leaverPage);
  await leaverPage.click("#sign-out-everywhere button");
  await leaverPage.waitForSelector(".confirm-dialog");
  await leaverPage.screenshot({ path: `${shotsDir}/05h2-sign-out-everywhere-dialog.png` });
  await clickText(".confirm-dialog button", "Cancel", leaverPage);
  await switchViewport({ width: 390, height: 780, isMobile: true, hasTouch: true }, leaverPage);
  await leaverPage.waitForSelector("#sign-out-everywhere button");
  await leaverPage.click("#sign-out-everywhere button");
  await leaverPage.waitForSelector(".confirm-dialog");
  await leaverPage.screenshot({ path: `${shotsDir}/05h2-sign-out-everywhere-dialog-phone.png` });
  await clickText(".confirm-dialog button", "Sign out everywhere", leaverPage);
  await leaverPage.waitForFunction(() => [...document.querySelectorAll(".confirm-dialog h2")].some((h) => h.textContent === "Confirm your password"));
  await leaverPage.type(".confirm-dialog input[type=password]", leaver.password);
  await clickText(".confirm-dialog button", "Confirm", leaverPage);
  await leaverPage.waitForFunction(() => location.pathname === "/login", { timeout: 10000 });
  await secondDevicePage.waitForFunction(() => location.pathname === "/login", { timeout: 15000 });
  await leaverContext.close();
  await secondDeviceContext.close();

  step("themes: pick a preset, edit a custom theme, paste and share one, keep it after a reload");
  const boardUrl = page.url();
  const topbarColor = () => page.$eval(".topbar", (bar) => getComputedStyle(bar).backgroundColor);
  const waitForTopbar = (rgb) => page.waitForFunction((rgb) => getComputedStyle(document.querySelector(".topbar")).backgroundColor === rgb, { timeout: 5000 }, rgb);
  const patchMe = (patch) =>
    page.evaluate(
      (patch) => fetch("/api/me", { method: "PATCH", headers: { "Content-Type": "application/json", "X-Requested-With": "lanes" }, body: JSON.stringify(patch) }).then((response) => response.status),
      patch,
    );
  const colorThemeOfMe = () => page.evaluate(() => fetch("/api/me").then((response) => response.json()).then((me) => me.color_theme));
  /** Sets a colour input the way a person does: React only listens to the input event. */
  const setColor = (label, value) =>
    page.evaluate(
      (label, value) => {
        const input = [...document.querySelectorAll(".theme-color-input")].find((el) => el.textContent.includes(label)).querySelector('input[type="color"]');
        Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value").set.call(input, value);
        input.dispatchEvent(new Event("input", { bubbles: true }));
      },
      label,
      value,
    );

  await openSettingsPage("/settings/preferences");
  await clickText(".theme-tile", "Ollert");
  await waitForTopbar("rgb(0, 121, 191)");
  if ((await colorThemeOfMe()) !== "ollert") problems.push("themes: picking a preset is not stored on the server");

  // A custom theme: the contrast list tells how it reads, and a pale primary is adjusted, not allowed to fail.
  await setColor("Primary", "#7a1f5c");
  await setColor("Top bar", "#7a1f5c");
  await page.waitForSelector(".theme-checks .pass");
  if (await page.$(".theme-checks .fail")) problems.push("themes: the contrast guard let a custom theme fall below AA");
  await page.$eval(".theme-checks", (el) => el.scrollIntoView({ block: "center" }));
  await shot("07a-theme-editor-light");
  await clickText(".settings-page button", "Use custom theme");
  await waitForTopbar("rgb(122, 31, 92)");
  if ((await colorThemeOfMe()) !== "#7a1f5c,#7a1f5c") problems.push("themes: the custom theme is not stored");
  await setColor("Primary", "#ffff00");
  await page.waitForFunction(() => [...document.querySelectorAll('.theme-section [role="status"]')].some((note) => note.textContent.includes("adjusted")));
  await clickText(".settings-page button", "Use custom theme");
  const primaryAfterGuard = await page.evaluate(() => getComputedStyle(document.documentElement).getPropertyValue("--primary").trim());
  if (primaryAfterGuard === "#ffff00") problems.push("themes: a yellow primary was applied unguarded (white text on it would be unreadable)");

  // Pasting: junk is refused with a message, a theme string is used.
  await page.type('input[aria-label="Paste a theme"]', "javascript:alert(1)");
  await clickText(".settings-page button", "Use pasted theme");
  await page.waitForFunction(() => [...document.querySelectorAll('.theme-section [role="status"]')].some((note) => note.textContent.includes("not a theme")));
  await page.$eval('input[aria-label="Paste a theme"]', (input) => (input.value = ""));
  await page.type('input[aria-label="Paste a theme"]', "#0E7490,#0F3D4C");
  await clickText(".settings-page button", "Use pasted theme");
  await waitForTopbar("rgb(15, 61, 76)");
  if ((await colorThemeOfMe()) !== "#0e7490,#0f3d4c") problems.push("themes: a pasted theme string is not stored in its canonical form");
  const shareString = await page.$eval('input[aria-label="Theme string"]', (input) => input.value);

  await page.reload();
  await page.waitForSelector(".topbar");
  if ((await topbarColor()) !== "rgb(15, 61, 76)") problems.push("themes: the theme is gone after a reload");
  if (!(await page.evaluate(() => localStorage.getItem("lanes.paint")))) problems.push("themes: no stored copy for the first paint");

  // A shared link only previews: nothing is saved until "Apply".
  await patchMe({ color_theme: "ember" });
  await page.goto(`${baseUrl}/?theme=${encodeURIComponent(shareString)}`);
  await page.waitForSelector(".theme-banner");
  await waitForTopbar("rgb(15, 61, 76)");
  if ((await colorThemeOfMe()) !== "ember") problems.push("themes: opening a shared link changed the theme without asking");
  if (new URL(page.url()).searchParams.has("theme")) problems.push("themes: the shared theme stays in the address");
  await shot("07b-theme-link-preview");
  await clickText(".theme-banner button", "Dismiss");
  await waitForTopbar("rgb(58, 33, 24)");
  await page.goto(`${baseUrl}/?theme=${encodeURIComponent("<script>alert(1)</script>")}`);
  await page.waitForSelector(".topbar");
  if (await page.$(".theme-banner")) problems.push("themes: a malformed shared theme was offered");
  await page.goto(`${baseUrl}/?theme=ollert`);
  await clickText(".theme-banner button", "Apply");
  await page.waitForSelector(".theme-banner", { hidden: true });
  if ((await colorThemeOfMe()) !== "ollert") problems.push("themes: Apply did not store the shared theme");
  await page.goto(boardUrl);

  // The gallery: a few themes in light, dark and on a phone.
  for (const id of ["ollert", "violet", "ocean", "contrast"]) {
    await patchMe({ color_theme: id });
    await page.reload();
    await page.waitForSelector(".card-front");
    await shot(`07c-theme-${id}-light`);
    await page.emulateMediaFeatures([{ name: "prefers-color-scheme", value: "dark" }]);
    await sleep(300);
    await shot(`07c-theme-${id}-dark`);
    await page.emulateMediaFeatures([{ name: "prefers-color-scheme", value: "light" }]);
  }
  await patchMe({ color_theme: "ollert" });
  await page.setViewport({ width: 390, height: 780, isMobile: true, hasTouch: true });
  await page.reload();
  await page.waitForSelector(".card-front");
  await shot("07c-theme-ollert-phone");
  await page.setViewport({ width: 1280, height: 800 });
  await patchMe({ color_theme: "" });
  await page.reload();
  await page.waitForSelector(".card-front");

  step("board themes: a board's theme shows on the board only; each person can switch it, and the backgrounds, off");
  const patchApi = (path, patch) =>
    page.evaluate(
      (path, patch) => fetch(`/api${path}`, { method: "PATCH", headers: { "Content-Type": "application/json", "X-Requested-With": "lanes" }, body: JSON.stringify(patch) }).then((response) => response.status),
      path,
      patch,
    );
  const boardThemePath = `/boards/${new URL(boardUrl).pathname.split("/")[2]}`;
  const EMBER_TOPBAR = "rgb(58, 33, 24)";
  const boardBackgroundImage = () => page.$eval(".board-page", (el) => getComputedStyle(el).backgroundImage);
  const ownBoardBackground = await boardBackgroundImage();
  // Setting it through the API reaches the open board with the live refetch, no reload.
  await patchApi(boardThemePath, { color_theme: "ember" });
  await waitForTopbar(EMBER_TOPBAR);
  await shot("07d-board-theme-light");
  await page.emulateMediaFeatures([{ name: "prefers-color-scheme", value: "dark" }]);
  await sleep(300);
  await shot("07d-board-theme-dark");
  await page.emulateMediaFeatures([{ name: "prefers-color-scheme", value: "light" }]);
  await page.goto(`${baseUrl}/`);
  await page.waitForSelector(".topbar");
  if ((await topbarColor()) === EMBER_TOPBAR) problems.push("board themes: the board's theme is worn on the home page");
  await page.goto(boardUrl);
  await waitForTopbar(EMBER_TOPBAR);
  // The two options are independent: backgrounds off keeps the theme, themes off keeps the background.
  await patchMe({ show_board_backgrounds: false });
  await page.reload();
  await waitForTopbar(EMBER_TOPBAR);
  if ((await boardBackgroundImage()) === ownBoardBackground) problems.push("board themes: the board keeps its background after backgrounds were turned off");
  await patchMe({ show_board_backgrounds: true, use_board_themes: false });
  await page.reload();
  await page.waitForSelector(".card-front");
  if ((await topbarColor()) === EMBER_TOPBAR) problems.push("board themes: the board's theme is worn by somebody who turned board themes off");
  if ((await boardBackgroundImage()) !== ownBoardBackground) problems.push("board themes: turning board themes off changed the background");
  await patchMe({ use_board_themes: true });
  await patchApi(boardThemePath, { color_theme: "" });
  await page.reload();
  await page.waitForSelector(".card-front");
  if ((await topbarColor()) === EMBER_TOPBAR) problems.push("board themes: the board's theme stays after it was removed");

  step("search finds a card and opens it");
  await page.keyboard.press("/");
  await page.keyboard.type("write the SPEC");
  await page.waitForSelector(".card-picker-result");
  await shot("05a-search");
  await page.click(".card-picker-result");
  await page.waitForSelector(".card-dialog");
  if (!page.url().includes("/c/")) problems.push("search result did not open the card dialog");
  if (!(await page.$eval(".card-dialog-title", (el) => el.textContent)).includes("Write the spec")) problems.push("search opened the wrong card");
  await page.keyboard.press("Escape");
  await page.waitForSelector(".card-dialog", { hidden: true });

  step("filter by label hides the other cards and survives a reload");
  const cardCount = async () => (await page.$$(".card-front")).length;
  await page.keyboard.press("f");
  await page.waitForSelector(".filter-panel");
  await page.click(".filter-panel fieldset:nth-of-type(1) .picker-row:nth-of-type(2) input");
  await sleep(300);
  await shot("05a2-filter-panel");
  await page.keyboard.press("Escape");
  if ((await cardCount()) !== 1) problems.push(`label filter should leave 1 card, found ${await cardCount()}`);
  if (!page.url().includes("labels=")) problems.push("filter is not in the URL");
  if (!(await page.$eval(".filter-status", (el) => el.textContent)).includes("1 card matches")) problems.push("filter status does not count the matches");
  await shot("05a3-filtered");
  await page.reload();
  await page.waitForSelector(".filter-status");
  await page.waitForSelector(".card-front");
  if ((await cardCount()) !== 1) problems.push("filter was lost on reload");
  await page.click(".card-front");
  await page.waitForSelector(".card-dialog");
  if (!page.url().includes("labels=")) problems.push("opening a card dropped the filter");
  await page.keyboard.press("Escape");
  await page.waitForSelector(".card-dialog", { hidden: true });
  if (!page.url().includes("labels=")) problems.push("closing a card dropped the filter");
  await clickText(".filter-status button", "Clear");
  await sleep(200);
  if ((await cardCount()) !== 3 || (await page.$(".filter-status"))) problems.push("clearing the filter did not bring the cards back");

  step("card links: a blocker marks the blocked card until it is in a Done list");
  const boardId = page.url().split("/b/")[1].split("/")[0];
  const cardFrontWithTitle = async (title) => {
    const handle = await page.evaluateHandle((title) => [...document.querySelectorAll(".card-front")].find((card) => card.textContent.includes(title)), title);
    return handle.asElement();
  };
  const hasBlockedBadge = (title) =>
    page.evaluate((title) => [...document.querySelectorAll(".card-front")].find((card) => card.textContent.includes(title))?.querySelector(".badge.blocked") != null, title);
  await (await cardFrontWithTitle("Build the thing")).click();
  await page.waitForSelector(".card-dialog");
  await clickText(".card-links button", "Add link");
  await page.waitForSelector(".add-link select option");
  const blocksOption = await page.$$eval(".add-link select option", (options) => options.find((option) => option.textContent === "blocks")?.value);
  await page.select(".add-link select", blocksOption);
  await page.type(".add-link input", "Ship it");
  await page.waitForSelector(".card-picker-result");
  await page.click(".card-picker-result");
  await page.waitForSelector(".link-row");
  const linkGroup = await page.$eval(".link-group", (el) => el.textContent);
  if (!linkGroup.includes("blocks") || !linkGroup.includes("Ship it")) problems.push(`links: the linked card section is wrong: "${linkGroup}"`);
  await shot("05g-card-links-light");
  await page.keyboard.press("Escape");
  await page.waitForSelector(".card-dialog", { hidden: true });
  await sleep(300);
  if (!(await hasBlockedBadge("Ship it"))) problems.push("links: the blocked card has no Blocked badge");
  if (await hasBlockedBadge("Build the thing")) problems.push("links: the blocker shows a Blocked badge");
  await shot("05h-blocked-badge");
  await page.keyboard.press("f");
  await page.waitForSelector(".filter-panel");
  await clickText(".filter-panel .picker-row", "Blocked by another card");
  await sleep(300);
  if ((await cardCount()) !== 1) problems.push(`links: the blocked filter should leave 1 card, found ${await cardCount()}`);
  await page.keyboard.press("Escape");
  await clickText(".filter-status button", "Clear");
  await sleep(200);

  await page.click(".list-slot:nth-child(3) .icon-button");
  await clickText(".popover .menu-item", "Mark as Done list");
  await sleep(300);
  if (!(await page.$(".list-done-mark"))) problems.push("links: the Done list has no marker");
  await drag(await cardFrontWithTitle("Build the thing"), (await page.$$(".list-cards"))[2]);
  await sleep(500);
  if (await hasBlockedBadge("Ship it")) problems.push("links: the Blocked badge stays after the blocker moved to a Done list");

  step("board settings: background, archive and restore");
  await openBoardSettings("background");
  await page.click('.settings-page [aria-label="Background gradient ocean"]');
  await sleep(300);
  await (await page.$('input[aria-label="Upload background photo"]')).uploadFile(photoPath);
  // The settings page has no board background, so the saved one is read from the API.
  const boardBackground = async () => (await api(`/boards/${boardId}`)).board.background;
  const waitForBackground = async (isWanted) => {
    for (let tries = 0; tries < 100; tries++) {
      if (isWanted(await boardBackground())) return;
      await sleep(100);
    }
    problems.push("board settings: the background did not change");
  };
  await waitForBackground((background) => background.startsWith("image:"));
  // Uploaded photos stay as tiles next to the colours; the one in use cannot be removed.
  await page.waitForSelector(".settings-page .swatch-photo");
  await (await page.$('input[aria-label="Upload background photo"]')).uploadFile(photoPath);
  await page.waitForFunction(() => document.querySelectorAll(".settings-page .swatch-photo").length === 2);
  const photoTiles = await page.$$eval(".settings-page .swatch-photo", (tiles) =>
    tiles.map((tile) => ({ isSelected: tile.querySelector(".swatch").classList.contains("selected"), hasRemove: !!tile.querySelector(".swatch-remove") })),
  );
  if (photoTiles.filter((tile) => tile.isSelected && tile.hasRemove).length !== 0 || photoTiles.filter((tile) => !tile.isSelected && tile.hasRemove).length !== 1) {
    problems.push(`background photo tiles: ${JSON.stringify(photoTiles)}`);
  }
  await shot("05b-settings");
  await page.evaluate(() => (document.documentElement.dataset.theme = "dark"));
  await shot("08i-settings-photos-dark");
  await page.evaluate(() => (document.documentElement.dataset.theme = "light"));
  await goToBoardSettingsPage("link-types");
  await page.waitForFunction(() => document.querySelector(".settings-page h1")?.textContent === "Link types");
  await shot("05b2-settings-link-types");
  await closeBoardSettings();
  // Switching to a touch viewport reloads the page, so the phone shot opens the settings again.
  await page.setViewport({ width: 390, height: 780, isMobile: true, hasTouch: true });
  await openBoardSettings("background");
  await page.waitForSelector(".settings-page .swatch-photo");
  await shot("09b-settings-photos-phone");
  await closeBoardSettings();
  await page.setViewport({ width: 1280, height: 800 });
  // Choosing the other photo makes it the background, and the one that is not in use can go.
  await openBoardSettings("background");
  await page.waitForSelector(".settings-page .swatch-photo");
  const backgroundBefore = await boardBackground();
  await page.click(".settings-page .swatch-photo:has(.swatch-remove) .swatch");
  await waitForBackground((background) => background !== backgroundBefore);
  await page.waitForSelector(".settings-page .swatch-photo:not(:has(.swatch.selected)) .swatch-remove");
  await page.click(".settings-page .swatch-photo .swatch-remove");
  await page.waitForFunction(() => document.querySelectorAll(".settings-page .swatch-photo").length === 1);
  await closeBoardSettings();
  // The archive lane is a board setting, off until an editor switches it on.
  if (await page.$(".archive-lane")) problems.push("archive lane: shown before it was switched on");
  await openBoardSettings("archive");
  await clickText(".settings-page .switch-row", "Show archive lane");
  await closeBoardSettings();
  await page.waitForSelector(".archive-lane");
  const openLists = async () => (await page.$$(".list:not(.archive)")).length;
  await page.click(".list-slot:nth-child(3) .icon-button");
  await clickText(".popover .menu-item", "Archive this list");
  await page.waitForSelector(".archive-lane .archive-lane-list");
  if ((await openLists()) !== 2) problems.push("archiving the third list did not remove it");
  await shot("05c-archived");
  await clickText(".archive-lane .archive-lane-list button", "Restore");
  await page.waitForFunction(() => document.querySelectorAll(".list:not(.archive)").length === 3);

  step("delete an archived list for good from the archive lane");
  await page.click(".list-slot:nth-child(3) .icon-button");
  await clickText(".popover .menu-item", "Archive this list");
  await page.waitForSelector(".archive-lane .archive-lane-list");
  await clickText(".archive-lane .archive-lane-list button", "Delete for good");
  await answerConfirm("Delete list");
  await page.waitForFunction(() => !document.querySelector(".archive-lane .archive-lane-list"));
  if ((await api(`/boards/${boardId}`)).lists.length !== 2) problems.push("deleted list is still on the board");

  step("archive lane and panel: a card moves into the lane, restore it and delete one for good from the panel");
  const firstListId = (await api(`/boards/${boardId}`)).lists[0].id;
  for (const title of ["Archive me", "Delete me"]) {
    await apiSend("POST", `/lists/${firstListId}/cards`, { title });
    await (await page.waitForFunction((title) => [...document.querySelectorAll(".card-front")].find((card) => card.textContent.includes(title)), {}, title)).asElement().click();
    await page.waitForSelector(".card-dialog");
    await clickText(".card-quick-actions button", "Archive");
    await page.waitForSelector(".card-dialog .archived-banner");
    if (await page.$(".card-dialog .composer-open")) problems.push("archived card dialog: still editable");
    if (title === "Archive me") await shot("05c2-archived-card");
    await page.keyboard.press("Escape");
    await page.waitForSelector(".card-dialog", { hidden: true });
  }
  await page.waitForFunction(() => document.querySelectorAll(".archive-lane .archive-lane-item:not(.archive-lane-list)").length === 2);
  await shot("05d-archive-lane-light");
  await page.evaluate(() => (document.documentElement.dataset.theme = "dark"));
  await shot("05e-archive-lane-dark");
  await page.evaluate(() => (document.documentElement.dataset.theme = "light"));

  // Restoring and deleting in the card dialog keep the lane in step without a reload.
  for (const title of ["Dialog restore", "Dialog delete"]) {
    await apiSend("POST", `/lists/${firstListId}/cards`, { title });
    await (await page.waitForFunction((title) => [...document.querySelectorAll(".card-front")].find((card) => card.textContent.includes(title)), {}, title)).asElement().click();
    await page.waitForSelector(".card-dialog");
    await clickText(".card-quick-actions button", "Archive");
    await page.waitForSelector(".card-dialog .archived-banner");
    await page.keyboard.press("Escape");
    await page.waitForSelector(".card-dialog", { hidden: true });
    await clickText(".archive-lane .archive-item-title", title);
    await page.waitForSelector(".card-dialog .archived-banner");
    if (title === "Dialog restore") {
      await clickText(".card-quick-actions button", "Restore");
      await page.waitForFunction(() => !document.querySelector(".card-dialog .archived-banner"));
    } else {
      await clickText(".card-quick-actions button", "Delete for good");
      await answerConfirm("Delete card");
      await page.waitForSelector(".card-dialog", { hidden: true });
    }
    await page.keyboard.press("Escape");
    await page.waitForFunction((title) => ![...document.querySelectorAll(".archive-lane .archive-item-title")].some((item) => item.textContent === title), {}, title);
  }
  await page.waitForFunction(() => [...document.querySelectorAll(".list-cards .card-front")].some((card) => card.textContent.includes("Dialog restore")));
  if ((await api(`/boards/${boardId}/archived?kind=cards`)).cards.length !== 2) problems.push("archive lane: restoring or deleting in the card dialog left the archive wrong");

  await page.click('.archive-lane [aria-label="Open the archive panel"]');
  await page.waitForSelector(".side-panel");
  // From the lane the panel only closes; from the board settings it also goes back to them.
  if (await page.$('.side-panel [aria-label="Back"]')) problems.push("archive panel: back arrow when opened from the lane");
  await page.keyboard.press("Escape");
  await page.waitForSelector(".side-panel", { hidden: true });
  // The corner button opens the same panel and hides while it is open.
  await page.click('.board-page [aria-label="Open the archive"]');
  await page.waitForSelector(".side-panel");
  if (await page.$('.board-page [aria-label="Open the archive"]')) problems.push("archive button: still shown with the panel open");
  await page.keyboard.press("Escape");
  await page.waitForSelector(".side-panel", { hidden: true });
  await openBoardSettings("archive");
  await clickText(".settings-page button", "Open archive");
  await page.waitForSelector('.side-panel [aria-label="Back"]');
  await page.click('.side-panel [aria-label="Back"]');
  await page.waitForSelector(".settings-page");
  await page.waitForSelector(".side-panel", { hidden: true });
  await closeBoardSettings();
  await page.click('.archive-lane [aria-label="Open the archive panel"]');
  await page.waitForSelector(".side-panel");
  await typeInto(".side-panel .archive-search", "Archive");
  await page.waitForFunction(() => document.querySelectorAll(".side-panel .archive-item").length === 1);
  await shot("05f-archive-panel-light");
  await page.evaluate(() => (document.documentElement.dataset.theme = "dark"));
  await shot("05g-archive-panel-dark");
  await page.evaluate(() => (document.documentElement.dataset.theme = "light"));
  // Phones get the panel at full width. The touch viewport reloads the page, so the panel is opened again.
  await switchViewport({ width: 390, height: 780, isMobile: true, hasTouch: true });
  await page.waitForSelector('.archive-lane [aria-label="Open the archive panel"]');
  await page.click('.archive-lane [aria-label="Open the archive panel"]');
  await page.waitForSelector(".side-panel .archive-item");
  if ((await page.$eval(".side-panel", (panel) => panel.offsetWidth)) < 380) problems.push("archive panel: not full width on a phone");
  await sleep(300); // the panel slides in
  await shot("09c-archive-panel-phone");
  await switchViewport({ width: 1280, height: 800 });
  await page.waitForSelector('.archive-lane [aria-label="Open the archive panel"]');
  await page.click('.archive-lane [aria-label="Open the archive panel"]');
  await page.waitForSelector(".side-panel");
  await typeInto(".side-panel .archive-search", "Archive");
  await page.waitForFunction(() => document.querySelectorAll(".side-panel .archive-item").length === 1);
  await clickText(".side-panel .archive-item button", "Restore");
  await page.waitForFunction(() => [...document.querySelectorAll(".list-cards .card-front")].some((card) => card.textContent.includes("Archive me")));
  await page.$eval(".side-panel .archive-search", (input) => (input.value = ""));
  await page.type(".side-panel .archive-search", "Delete");
  await page.waitForFunction(() => document.querySelectorAll(".side-panel .archive-item").length === 1);
  await clickText(".side-panel .archive-item button", "Delete for good");
  await answerConfirm("Delete card");
  await page.waitForFunction(() => document.querySelectorAll(".side-panel .archive-item").length === 0);
  if ((await api(`/boards/${boardId}/archived?kind=cards`)).cards.length !== 0) problems.push("archive panel: the card was not deleted for good");
  await page.click('.side-panel [role="tab"]:not([aria-selected="true"])');
  await page.waitForFunction(() => document.querySelector(".side-panel .archive-item") === null);
  await page.keyboard.press("Escape");
  await page.waitForSelector(".side-panel", { hidden: true });

  step("activity panel: shows the changes made, follows new ones live");
  await openBoardSettings("activity");
  await clickText(".settings-page button", "Open activity");
  await page.waitForSelector(".side-panel .archive-item");
  await page.waitForFunction(() => [...document.querySelectorAll(".side-panel .archive-item")].some((item) => item.textContent.includes("moved") || item.textContent.includes("added a card")));
  await clickText(".side-panel .archive-item-title", "Archive me");
  await page.waitForSelector(".card-dialog");
  await page.keyboard.press("Escape");
  await page.waitForSelector(".card-dialog", { hidden: true });
  await apiSend("POST", `/lists/${firstListId}/cards`, { title: "Live activity" });
  await page.waitForFunction(() => [...document.querySelectorAll(".side-panel .archive-item-title")].some((title) => title.textContent === "Live activity"));
  await shot("05f2-activity-panel");
  await page.keyboard.press("Escape");
  await page.waitForSelector(".side-panel", { hidden: true });

  // Back to a board without the lane for the steps that follow.
  await openBoardSettings("archive");
  await clickText(".settings-page .switch-row", "Show archive lane");
  await closeBoardSettings();
  await page.waitForSelector(".archive-lane", { hidden: true });

  step("delete board confirm: needs the title, Escape cancels, light, dark and phone");
  await openBoardSettings("danger");
  await clickText(".settings-page button", "Delete board");
  await page.waitForSelector(".confirm-dialog");
  if (!(await page.$eval(".confirm-dialog .danger-solid", (button) => button.disabled))) problems.push("delete board: the button is enabled before the title is typed");
  await shot("05r-delete-board-confirm-light");
  await page.evaluate(() => (document.documentElement.dataset.theme = "dark"));
  await shot("08h-delete-board-confirm-dark");
  await page.evaluate(() => (document.documentElement.dataset.theme = "light"));
  await page.type(".confirm-dialog input", "Sprint board");
  if (await page.$eval(".confirm-dialog .danger-solid", (button) => button.disabled)) problems.push("delete board: the button stays disabled after typing the title");
  await page.keyboard.press("Escape");
  await page.waitForSelector(".confirm-dialog", { hidden: true });
  if (!(await page.$(".settings-page"))) problems.push("Escape on the confirm dialog also closed the settings");
  await clickText(".settings-page button", "Delete board");
  await page.type(".confirm-dialog input", "Sprint board");
  await page.keyboard.press("Tab");
  await page.keyboard.press("Enter");
  await page.waitForSelector(".confirm-dialog", { hidden: true });
  if ((await api(`/boards/${page.url().split("/b/")[1].split("/")[0]}`)).board?.title !== "Sprint board") problems.push("Enter on Cancel deleted the board");
  await closeBoardSettings();

  step("delete a throwaway board with the typed title and Enter");
  const sprintUrl = page.url();
  const throwaway = await apiSend("POST", "/boards", { title: "Throwaway", visibility: "members" });
  await page.goto(`${baseUrl}/b/${throwaway.id}`);
  await openBoardSettings("danger");
  await clickText(".settings-page button", "Delete board");
  await page.type(".confirm-dialog input", "Throwaway");
  await page.keyboard.press("Enter");
  await page.waitForFunction(() => location.pathname === "/");
  const boards = await api("/boards");
  if (JSON.stringify(boards).includes(throwaway.id)) problems.push("the typed-title confirm did not delete the board");
  await page.goto(sprintUrl);
  // Switching to a touch viewport reloads the page, so the phone shot opens the settings again.
  await page.setViewport({ width: 390, height: 780, isMobile: true, hasTouch: true });
  await openBoardSettings("danger");
  await clickText(".settings-page button", "Delete board");
  await page.waitForSelector(".confirm-dialog");
  await shot("09a-delete-board-confirm-phone");
  await page.keyboard.press("Escape");
  await closeBoardSettings();
  await page.setViewport({ width: 1280, height: 800 });

  step("second user: add as viewer, check read-only view");
  const other = await browser.createBrowserContext();
  const otherPage = await other.newPage();
  await otherPage.setViewport({ width: 1280, height: 800 });
  otherPage.on("pageerror", (error) => problems.push(`other pageerror: ${error.message}`));
  await otherPage.goto(`${baseUrl}/register`);
  await otherPage.waitForSelector('input[autocomplete="name"]');
  await otherPage.type('input[autocomplete="name"]', "Olive Observer");
  await otherPage.type('input[type="email"]', `obs-${unique}@example.com`);
  await otherPage.type('input[type="password"]', "correct horse battery");
  await otherPage.click("button.primary");
  await otherPage.waitForSelector(".topbar .avatar");
  await openBoardSettings("people");
  await page.type('.settings-page input[aria-label="Search people"]', `obs-${unique}`);
  // Keyboard only: the person comes first, then the role (viewer unless changed), then Add. The matches float over the page.
  await page.waitForSelector('.user-results [role="option"][aria-selected="true"]');
  if (!(await page.$eval(".user-results", (list) => getComputedStyle(list).position === "absolute"))) problems.push("add person: the matches do not float");
  await page.keyboard.press("ArrowDown"); // the only match: the highlight wraps around
  await page.keyboard.press("Enter");
  await page.waitForFunction(() => document.activeElement?.getAttribute("aria-label") === "Role to add as");
  if ((await page.$eval('select[aria-label="Role to add as"]', (select) => select.value)) !== "viewer") problems.push("add person: the role does not default to viewer");
  await page.keyboard.press("Tab");
  await page.keyboard.press("Enter");
  await page.waitForSelector('.settings-page select[aria-label="Role of Olive Observer"]');
  if ((await page.$eval('select[aria-label="Role of Olive Observer"]', (select) => select.value)) !== "viewer") problems.push("add person: the new member is not a viewer");
  await closeBoardSettings();
  await otherPage.goto(`${baseUrl}/b/${boardId}`);
  await otherPage.waitForSelector(".board-page");
  await sleep(400);
  if ((await otherPage.$$(".composer-open")).length) problems.push("viewer sees composers");
  await otherPage.screenshot({ path: `${shotsDir}/05d-viewer.png` });

  step("table and calendar views of a board: switch, sort, open a card, drag a due date, a viewer cannot drag");
  const localKey = (date) => `${date.getFullYear()}-${String(date.getMonth() + 1).padStart(2, "0")}-${String(date.getDate()).padStart(2, "0")}`;
  const today = new Date();
  const dueOn = (day) => new Date(today.getFullYear(), today.getMonth(), day, 15, 30);
  const plannedCard = (await api(`/boards/${boardId}`)).cards[0];
  await apiSend("PATCH", `/cards/${plannedCard.id}`, { due_at: dueOn(10).toISOString() });
  const dueOfPlannedCard = async () => new Date((await api(`/cards/${plannedCard.id}`)).due_at).getTime();
  const waitForDue = async (expected, what) => {
    for (let attempt = 0; attempt < 20 && (await dueOfPlannedCard()) !== expected.getTime(); attempt++) await sleep(250);
    if ((await dueOfPlannedCard()) !== expected.getTime()) problems.push(`views: ${what} did not change the due date on the server`);
  };
  /** Drops the calendar chip with the title on a day's cell with synthetic drag events (a real drag needs a pointer the browser treats as native). */
  const dropChipOnDay = (target, title, key) =>
    target.evaluate(
      (title, key) => {
        const chip = [...document.querySelectorAll(".calendar-card")].find((element) => element.textContent === title);
        const cell = document.querySelector(`.calendar-day[data-day="${key}"]`);
        const dataTransfer = new DataTransfer();
        const fire = (element, type) => element.dispatchEvent(new DragEvent(type, { bubbles: true, cancelable: true, dataTransfer }));
        fire(chip, "dragstart");
        fire(cell, "dragover");
        fire(cell, "drop");
        fire(chip, "dragend");
      },
      title,
      key,
    );
  const rowTitles = () => page.$$eval(".card-table-title", (cells) => cells.map((cell) => cell.textContent));
  const switchView = (name) => clickText(".board-header .view-switch button", name);

  await page.goto(`${baseUrl}/b/${boardId}`);
  await page.waitForSelector(".card-front");
  await switchView("Table");
  await page.waitForSelector(".card-table");
  if (!page.url().includes("view=table")) problems.push("views: the table is not in the URL");
  const boardCards = (await api(`/boards/${boardId}`)).cards;
  if ((await rowTitles()).length !== boardCards.length) problems.push(`views: the table has ${(await rowTitles()).length} rows for ${boardCards.length} cards`);
  await clickText(".card-table-sort", "Card");
  const ascending = boardCards.map((card) => card.title).sort((a, b) => a.toLowerCase().localeCompare(b.toLowerCase()));
  if ((await rowTitles()).join("|") !== ascending.join("|")) problems.push(`views: sorting by card gave ${(await rowTitles()).join("|")}`);
  await clickText(".card-table-sort", "Card");
  if ((await rowTitles()).join("|") !== [...ascending].reverse().join("|")) problems.push("views: sorting again did not reverse the order");
  await shot("05e-table");
  await clickText(".card-table-title button", plannedCard.title);
  await page.waitForSelector(".card-dialog");
  if (!page.url().includes("/c/") || !page.url().includes("view=table")) problems.push(`views: opening a row lost the card route or the view (${page.url()})`);
  await page.keyboard.press("Escape");
  await page.waitForSelector(".card-dialog", { hidden: true });
  if (!(await page.$(".card-table"))) problems.push("views: closing the card did not return to the table");
  await page.goto(`${baseUrl}/b/${boardId}`);
  await page.waitForSelector(".card-table");

  await switchView("Calendar");
  await page.waitForSelector(".calendar-grid");
  if (!(await page.$(".calendar-day.today"))) problems.push("views: the calendar does not mark today");
  const chipOnDay = (day) => page.$(`.calendar-day[data-day="${localKey(dueOn(day))}"] .calendar-card`);
  if (!(await chipOnDay(10))) problems.push("views: the card is not on its due day");
  await shot("05f-calendar");
  await dropChipOnDay(page, plannedCard.title, localKey(dueOn(11)));
  await waitForDue(dueOn(11), "dragging a card to another day");
  if (!(await chipOnDay(11))) problems.push("views: the dragged card did not move to the new day");
  const monthTitle = () => page.$eval(".calendar-title", (title) => title.textContent);
  const thisMonth = await monthTitle();
  await page.click('.calendar-bar [aria-label="Next month"]');
  if ((await monthTitle()) === thisMonth) problems.push("views: Next month did not change the month");
  await clickText(".calendar-bar button", "Today");
  if ((await monthTitle()) !== thisMonth) problems.push("views: Today did not come back to this month");
  await clickText(".calendar-bar .view-switch button", "Week");
  await page.waitForSelector(".calendar-grid.week");
  await clickText(".calendar-bar .view-switch button", "Month");

  // A phone scrolls the table and the grid inside their panels, never the page.
  await page.setViewport({ width: 390, height: 780, isMobile: true, hasTouch: true });
  await page.waitForSelector(".calendar-grid");
  await sleep(500);
  if (await page.evaluate(() => document.documentElement.scrollWidth > window.innerWidth)) problems.push("views: the calendar scrolls the page sideways on a phone");
  await switchView("Table");
  await page.waitForSelector(".card-table");
  if (await page.evaluate(() => document.documentElement.scrollWidth > window.innerWidth)) problems.push("views: the table scrolls the page sideways on a phone");
  if (!(await page.$eval(".card-table-scroll", (scroll) => scroll.scrollWidth > scroll.clientWidth))) problems.push("views: the table does not scroll inside its panel on a phone");
  await shot("05g-table-phone");
  await page.setViewport({ width: 1280, height: 800 });
  await page.waitForSelector(".card-table");

  await otherPage.goto(`${baseUrl}/b/${boardId}?view=calendar`);
  await otherPage.waitForSelector(".calendar-grid");
  if (!(await otherPage.$(".calendar-card")) || (await otherPage.$(".calendar-card[draggable='true']"))) problems.push("views: a viewer sees no calendar cards or can drag them");
  await otherPage.goto(`${baseUrl}/b/${boardId}?view=board`);
  await otherPage.waitForSelector(".list-cards");

  step("workspace cards page: table and calendar over the boards, scope, assigned to me, drag a due date");
  await page.goto(`${baseUrl}/settings/cards`);
  await page.waitForSelector(".cards-page .card-table");
  if (new URL(page.url()).pathname !== "/cards") problems.push("workspace: /settings/cards did not lead to /cards");
  const rowsMatch = async (query, what) => {
    const expected = (await api(`/me/cards${query}`)).cards.length;
    try {
      await page.waitForFunction((count) => document.querySelectorAll(".card-table-row").length === count, { timeout: 5000 }, expected);
    } catch {
      problems.push(`workspace: ${what} shows ${(await rowTitles()).length} rows, the API lists ${expected}`);
    }
    return expected;
  };
  await rowsMatch("", "all boards");
  if (!(await rowTitles()).includes(plannedCard.title)) problems.push("workspace: the card of the team board is missing");
  if (!(await page.$(".card-table th"))) problems.push("workspace: no table header");
  await shot("05h-workspace-table");
  const scopeSelect = 'select[aria-label="Which boards"]';
  const teamScope = await page.$eval(`${scopeSelect} option[value^="team:"]`, (option) => option.value);
  await page.select(scopeSelect, teamScope);
  if ((await rowsMatch(`?scope=${encodeURIComponent(teamScope)}`, "the team scope")) === 0) problems.push("workspace: the team scope lists nothing");
  await page.select(scopeSelect, "personal");
  await rowsMatch("?scope=personal", "personal boards");
  await page.select(scopeSelect, "all");
  await page.click('.cards-page-bar input[type="checkbox"]');
  await rowsMatch("?assigned=true", "assigned to me");
  if (!page.url().includes("assigned=true")) problems.push("workspace: the filter is not in the URL");
  await page.click('.cards-page-bar input[type="checkbox"]');
  await rowsMatch("", "all boards again");
  await clickText(".card-table-title button", plannedCard.title);
  await page.waitForSelector(".card-dialog");
  if (!new URL(page.url()).pathname.startsWith(`/b/${boardId}/c/`)) problems.push("workspace: a row did not open its card");
  await page.goto(`${baseUrl}/cards?view=calendar`);
  await page.waitForSelector(".cards-page .calendar-grid");
  // The workspace calendar fetches its cards after the grid is drawn, so wait for the chip.
  try {
    await page.waitForSelector(`.calendar-day[data-day="${localKey(dueOn(11))}"] .calendar-card`, { timeout: 5000 });
  } catch {
    problems.push("workspace: the calendar lacks the card on its due day");
  }
  await shot("05i-workspace-calendar");
  await dropChipOnDay(page, plannedCard.title, localKey(dueOn(12)));
  await waitForDue(dueOn(12), "dragging a card in the workspace calendar");
  await page.goto(`${baseUrl}/b/${boardId}?view=board`);
  await page.waitForSelector(".card-front");

  step("live updates: changes of the first user reach the second without a reload");
  const lists = (await api(`/boards/${boardId}`)).lists;
  const createdCard = await apiSend("POST", `/lists/${lists[0].id}/cards`, { title: "Live card" });
  const cardInList = (listIndex, title) =>
    [...document.querySelectorAll(".list-cards")[listIndex]?.querySelectorAll(".card-front") ?? []].some((card) => card.textContent.includes(title));
  try {
    await otherPage.waitForFunction(cardInList, { timeout: 5000 }, 0, "Live card");
    await apiSend("POST", `/cards/${createdCard.id}/move`, { list_id: lists[1].id, index: 0 });
    await otherPage.waitForFunction(cardInList, { timeout: 5000 }, 1, "Live card");
  } catch (error) {
    problems.push(`live updates: the second user did not see the change (${error.message})`);
  }

  step("live updates: a stream the server refused once (a restart answers 502) comes back with the board");
  // The tab leaves and returns like a page in the back/forward cache, so that it opens its stream again; that one is refused.
  let refusals = 0;
  await otherPage.setRequestInterception(true);
  otherPage.on("request", (request) => {
    if (new URL(request.url()).pathname === "/api/me/events" && refusals++ === 0) void request.respond({ status: 502, contentType: "text/html", body: "<html>502 Bad Gateway</html>" });
    else void request.continue();
  });
  await otherPage.evaluate((path) => {
    const realFetch = window.fetch;
    window.boardReads = 0;
    window.fetch = (input, init) => {
      if (new URL(typeof input === "string" ? input : input.url, location.href).pathname === path) window.boardReads++;
      return realFetch(input, init);
    };
  }, `/api/boards/${boardId}`);
  await otherPage.evaluate(() => {
    window.dispatchEvent(new Event("pagehide"));
    window.dispatchEvent(new Event("pageshow"));
  });
  try {
    await otherPage.waitForSelector(".live-status");
  } catch (error) {
    problems.push(`live updates: the page did not say the stream is down after a refusal (${error.message})`);
  }
  // Once the resync has refetched, only the board stream can bring the next change.
  await otherPage.waitForFunction(() => window.boardReads > 0);
  await apiSend("POST", `/lists/${lists[0].id}/cards`, { title: "After the refusal" });
  try {
    await otherPage.waitForFunction(cardInList, { timeout: 15000 }, 0, "After the refusal");
    await otherPage.waitForSelector(".live-status", { hidden: true });
  } catch (error) {
    problems.push(`live updates: the board stream did not come back after a refusal (${error.message})`);
  }
  if (refusals < 1) problems.push("live updates: the test did not refuse the stream");
  otherPage.removeAllListeners("request");
  await otherPage.setRequestInterception(false);

  step("chat: two users talk in the board channel");
  const members = (await api(`/boards/${boardId}`)).members;
  const observer = members.find((member) => member.name === "Olive Observer");
  await apiSend("PATCH", `/boards/${boardId}/members/${observer.user_id}`, { role: "editor" });
  const openChat = async (target) => {
    if (!(await target.$(".chat-panel:not([hidden])"))) await target.click(".chat-rail-button");
    await target.waitForSelector(".chat-panel:not([hidden]) .chat-editor");
  };
  const closeChat = async (target) => {
    await target.click('.chat-panel [aria-label="Close chat"]');
    await target.waitForSelector(".chat-panel", { hidden: true });
  };
  const send = async (target, typeSteps) => {
    await target.click(".chat-editor");
    for (const text of typeSteps) await target.keyboard.type(text);
    await target.keyboard.press("Enter");
  };
  await otherPage.reload();
  await otherPage.waitForSelector(".board-page");
  await openChat(page);
  const boardWidthWithChat = await page.$eval(".board-page", (el) => el.getBoundingClientRect().width);
  if (boardWidthWithChat > 1280 - 360 - 44 + 1) problems.push(`chat: the panel does not push the board aside (${boardWidthWithChat}px wide)`);
  const channelTitle = await page.$eval(".chat-header h2", (el) => el.textContent);
  if (!channelTitle.includes("Sprint board")) problems.push(`chat: the board's channel is not preselected ("${channelTitle}")`);

  await page.click(".chat-editor");
  await page.keyboard.type("hey @Oli");
  await page.waitForSelector(".chat-picker .member-picker-result");
  await page.keyboard.press("Enter");
  await page.keyboard.type("see #ship");
  await page.waitForSelector(".chat-picker .card-picker-result");
  await page.click(".chat-picker .card-picker-result");
  await page.keyboard.type("please");
  await shot("11-chat-composer");
  await page.keyboard.press("Enter");
  await page.waitForSelector(".chat-message .chat-chip-card");
  await sleep(300);

  try {
    await otherPage.waitForFunction(() => document.querySelector(".chat-rail .chat-badge.mention")?.textContent === "1", { timeout: 5000 });
  } catch {
    problems.push("chat: the second user got no unread badge for the mention");
  }
  await openChat(otherPage);
  await otherPage.waitForSelector(".chat-message .chat-chip-card");
  await sleep(500);
  if (await otherPage.$(".chat-rail .chat-badge")) problems.push("chat: the badge stays after reading the channel");
  const received = await otherPage.$eval(".chat-message", (el) => el.textContent);
  if (!received.includes("@Olive Observer") || !received.includes("#Ship it")) problems.push(`chat: message text is wrong: "${received}"`);
  await otherPage.screenshot({ path: `${shotsDir}/12-chat-other.png` });

  await otherPage.click(".chat-chip-card");
  await otherPage.waitForSelector(".card-dialog");
  if (!(await otherPage.$eval(".card-dialog-title", (el) => el.textContent)).includes("Ship it")) problems.push("chat: the card chip opened the wrong card");
  await otherPage.keyboard.press("Escape");
  await otherPage.waitForSelector(".card-dialog", { hidden: true });

  await otherPage.hover(".chat-message");
  await otherPage.click('.chat-message [aria-label="Reply in thread"]');
  await otherPage.waitForSelector(".chat-header h2 small");
  await otherPage.waitForSelector(".chat-editor");
  await send(otherPage, ["on it"]);
  await otherPage.waitForSelector(".chat-message + .chat-message");
  try {
    await page.waitForFunction(() => document.querySelector(".chat-thread-link")?.textContent.includes("1 reply"), { timeout: 5000 });
  } catch {
    problems.push("chat: the first user did not see the thread reply live");
  }
  await page.click(".chat-thread-link");
  await page.waitForSelector(".chat-message + .chat-message");
  await shot("13-chat-thread");
  await page.click('.chat-panel [aria-label="Back"]');
  await page.waitForSelector(".chat-thread-link");

  await page.hover(".chat-message");
  await page.click('.chat-message [aria-label="Edit message"]');
  await page.waitForSelector(".chat-message .chat-editor");
  await page.keyboard.type(" edited");
  await page.keyboard.press("Enter");
  await page.waitForFunction(() => document.querySelector(".chat-message-edited"));

  step("chat: a hidden card shows as a placeholder");
  await otherPage.click('.chat-panel [aria-label="Back"]');
  const secret = await apiSend("POST", "/boards", { title: "Private notes", visibility: "members" });
  const secretLists = await apiSend("POST", `/boards/${secret.id}/lists`, { title: "Notes" });
  const secretCard = await apiSend("POST", `/lists/${secretLists.id}/cards`, { title: "Salary talk" });
  const channels = await api("/chat/channels");
  const sprintChannel = channels.find((channel) => channel.name === "Sprint board");
  await apiSend("POST", `/chat/channels/${sprintChannel.id}/messages`, { body: `secret: #card:${secretCard.id}` });
  await otherPage.waitForFunction(() => document.body.textContent.includes("#hidden card"), { timeout: 5000 });
  if ((await otherPage.content()).includes("Salary talk")) problems.push("chat: the title of a hidden card reached the second user");
  await otherPage.screenshot({ path: `${shotsDir}/14-chat-hidden-card.png` });

  step("chat: an image uploaded from the composer shows as a thumbnail for both users");
  await (await page.$('.chat-composer input[aria-label="Upload files"]')).uploadFile(photoPath);
  await page.waitForSelector(".chat-composer-files .chat-file-preview");
  // A long name must be cut short in the narrow panel (the panel is as narrow as a phone screen).
  const longNamePath = `${shotsDir}/${"a-very-long-file-name-".repeat(6)}.txt`;
  writeFileSync(longNamePath, "long\n");
  await (await page.$('.chat-composer input[aria-label="Upload files"]')).uploadFile(longNamePath);
  await page.waitForSelector(".chat-composer-files li:nth-child(2):not(.is-uploading)");
  await page.click(".chat-editor");
  await page.keyboard.type("a screenshot");
  await page.keyboard.press("Enter");
  const thumbnailLoaded = (target) =>
    target.waitForFunction(() => [...document.querySelectorAll(".chat-thumbnail")].some((img) => img.naturalWidth === 320), { timeout: 5000 });
  try {
    await thumbnailLoaded(page);
    await thumbnailLoaded(otherPage);
  } catch {
    problems.push("chat: the uploaded image is not shown as a thumbnail for both users");
  }
  if (await page.$(".chat-composer-files")) problems.push("chat: the sent file stays in the composer");
  if (await page.$eval(".chat-panel", (el) => el.scrollWidth > el.clientWidth)) problems.push("chat: a long file name makes the panel scroll sideways");
  await shot("14b-chat-image");

  step("chat: typing shows to the other user and goes away again");
  await otherPage.click(".chat-editor");
  await otherPage.keyboard.type("hold on, I am wri");
  try {
    await page.waitForFunction(() => document.querySelector(".chat-typing")?.textContent === "Olive Observer is typing…", { timeout: 5000 });
    await shot("14c-chat-typing");
    await page.waitForFunction(() => document.querySelector(".chat-typing")?.textContent === "", { timeout: 10000 });
  } catch {
    problems.push("chat: the typing notice did not show or did not go away");
  }
  if ((await otherPage.$eval(".chat-typing", (el) => el.textContent)) !== "") problems.push("chat: the typer sees their own typing notice");
  await closeChat(otherPage);

  step("reactions: a card, a comment and a chat message; chips toggle, the second user sees them live");
  const reactCard = await apiSend("POST", `/lists/${lists[0].id}/cards`, { title: "React to me" });
  await apiSend("POST", `/cards/${reactCard.id}/comments`, { body: "A comment to react to" });
  const cardUrl = `${baseUrl}/b/${boardId}/c/${reactCard.id}`;
  const chip = (target, scope, text) =>
    target.waitForFunction(
      (scope, text) => [...document.querySelectorAll(`${scope} .reaction-chip`)].some((chip) => chip.textContent.replace(/\s+/g, " ").trim() === text),
      { timeout: 5000 },
      scope,
      text,
    );
  const noChip = (target, scope) => target.waitForFunction((scope) => !document.querySelector(`${scope} .reaction-chip`), { timeout: 5000 }, scope);
  const pickEmoji = async (target, scope, name) => {
    await target.click(`${scope} .reaction-add`);
    await target.waitForSelector(".emoji-picker");
    await target.click(`.emoji-curated [aria-label="${name}"]`);
    await target.waitForSelector(".emoji-picker", { hidden: true });
  };
  const onCard = ".card-main > .reaction-bar";
  const onComment = ".comment .reaction-bar";
  await page.goto(cardUrl);
  await page.waitForSelector(".card-dialog .comment");
  await otherPage.goto(cardUrl);
  await otherPage.waitForSelector(".card-dialog .comment");

  // The card: the first user reacts, the second sees it live and joins, the first takes theirs back.
  await page.click(`${onCard} .reaction-add`);
  await page.waitForSelector(".emoji-picker .emoji-list section");
  await shot("15-reaction-picker-light");
  await page.click(".emoji-picker .emoji-curated button");
  await chip(page, onCard, "👍 1");
  await chip(otherPage, onCard, "👍 1");
  if (await otherPage.$(`${onCard} .reaction-chip.mine`)) problems.push("reactions: the second user sees the first one's chip as theirs");
  await otherPage.click(`${onCard} .reaction-chip`);
  await chip(otherPage, onCard, "👍 2");
  await chip(page, onCard, "👍 2");
  const who = await page.$eval(`${onCard} .reaction-chip`, (el) => el.title);
  if (!who.includes("Erin E2E") || !who.includes("Olive Observer")) problems.push(`reactions: the chip does not say who reacted ("${who}")`);
  await page.click(`${onCard} .reaction-chip`);
  await chip(page, onCard, "👍 1");
  await chip(otherPage, onCard, "👍 1");
  await otherPage.click(`${onCard} .reaction-chip`);
  await noChip(page, onCard);
  await noChip(otherPage, onCard);

  // A comment: the picker searches the names of all emoji.
  await page.hover(".comment");
  await page.click(`${onComment} .reaction-add`);
  await page.waitForSelector(".emoji-picker .emoji-list section");
  await page.type('.emoji-picker input[type="search"]', "party");
  await page.waitForSelector(".emoji-picker .emoji-grid .emoji-button");
  await page.click('.emoji-picker .emoji-grid [aria-label="party popper"]');
  await chip(page, onComment, "🎉 1");
  await chip(otherPage, onComment, "🎉 1");
  await page.click(`${onComment} .reaction-chip`);
  await noChip(page, onComment);
  await noChip(otherPage, onComment);
  await pickEmoji(page, onComment, "party popper");
  await chip(otherPage, onComment, "🎉 1");
  await pickEmoji(page, onCard, "red heart");
  await chip(otherPage, onCard, "❤️ 1");
  await sleep(300);
  await shot("16-reactions-card-light");
  await page.setViewport({ width: 390, height: 780, isMobile: true, hasTouch: true });
  await sleep(500);
  await shot("17-reactions-card-phone");
  await page.setViewport({ width: 1280, height: 800 });
  await page.emulateMediaFeatures([{ name: "prefers-color-scheme", value: "dark" }]);
  await sleep(300);
  await shot("18-reactions-card-dark");
  await page.click(`${onCard} .reaction-add`);
  await page.waitForSelector(".emoji-picker .emoji-list section");
  await shot("19-reaction-picker-dark");
  await page.keyboard.press("Escape");
  await page.emulateMediaFeatures([]);
  await page.keyboard.press("Escape");
  await page.waitForSelector(".card-dialog", { hidden: true });
  await otherPage.keyboard.press("Escape");
  await otherPage.waitForSelector(".card-dialog", { hidden: true });

  // The board's card shows the card's chips and adds a reaction from its "+", without opening the card.
  const onTile = ".card-front .reaction-bar";
  const reactTile = () => page.evaluateHandle(() => [...document.querySelectorAll(".card-front")].find((el) => el.textContent.includes("React to me")));
  await chip(page, onTile, "❤️ 1");
  await chip(otherPage, onTile, "❤️ 1");
  const tile = (await reactTile()).asElement();
  await tile.hover();
  await (await tile.$('[aria-label="Add reaction"]')).click();
  await page.waitForSelector(".emoji-picker .emoji-list section");
  await page.click('.emoji-curated [aria-label="thumbs up"]');
  await page.waitForSelector(".emoji-picker", { hidden: true });
  await chip(page, onTile, "👍 1");
  await chip(otherPage, onTile, "👍 1");
  if ((await page.$(".card-dialog")) || page.url().includes("/c/")) problems.push("board reactions: adding a reaction from the card on the board opened the card");
  const label = await tile.$eval(".reaction-chip.mine", (el) => el.getAttribute("aria-label"));
  if (!label.startsWith("React with ") || !label.endsWith("1 person, including you")) problems.push(`board reactions: unexpected chip label "${label}"`);
  await tile.hover();
  await shot("21-board-reactions-light");
  // On a phone (hover: none) the "+" is always there and must not cover the title, cover or labels.
  const richCard = await apiSend("POST", `/lists/${lists[0].id}/cards`, { title: "A rather long title that wraps onto a second and a third line on a phone screen" });
  await apiSend("PATCH", `/cards/${richCard.id}`, { cover_color: "green" });
  const [firstLabel] = (await api(`/boards/${boardId}`)).labels;
  if (firstLabel) await apiSend("PUT", `/cards/${richCard.id}/labels/${firstLabel.id}`, {});
  await closeChat(page);
  await page.setViewport({ width: 390, height: 780, isMobile: true, hasTouch: true });
  await page.reload();
  await page.waitForSelector(".card-front .reaction-add");
  await chip(page, onTile, "❤️ 1");
  await page.screenshot({ path: `${shotsDir}/21b-board-reactions-phone.png` });
  await page.setViewport({ width: 1280, height: 800 });
  await page.reload();
  await page.waitForSelector(".card-front");
  await openChat(page);
  for (const emojiName of ["👍 1", "❤️ 1"]) {
    const toggled = await page.evaluateHandle((text) => [...document.querySelectorAll(".card-front .reaction-chip")].find((el) => el.textContent.replace(/\s+/g, " ").trim() === text), emojiName);
    await toggled.asElement().click();
  }
  await noChip(page, onTile);
  await noChip(otherPage, onTile);
  if ((await page.$(".card-dialog")) || page.url().includes("/c/")) problems.push("board reactions: a chip on the card on the board opened the card");

  // A chat message: the first user reacts to the first message, the second sees and removes it.
  const onMessage = ".chat-message .reaction-bar";
  await openChat(page);
  await openChat(otherPage);
  await page.waitForSelector(".chat-message");
  await page.hover(".chat-message");
  await pickEmoji(page, onMessage, "thumbs up");
  await chip(page, onMessage, "👍 1");
  await chip(otherPage, onMessage, "👍 1");
  await otherPage.click(`${onMessage} .reaction-chip`);
  await chip(otherPage, onMessage, "👍 2");
  await chip(page, onMessage, "👍 2");
  await shot("20-reactions-chat");
  await page.click(`${onMessage} .reaction-chip`);
  await otherPage.click(`${onMessage} .reaction-chip`);
  await noChip(page, onMessage);
  await noChip(otherPage, onMessage);
  await closeChat(otherPage);

  step("notifications: a watched card, the live bell, the panel and clicking through");
  const readBadge = () => otherPage.evaluate(() => document.querySelector(".bell-badge")?.textContent ?? "");
  const waitForBadge = (text) =>
    otherPage.waitForFunction((expected) => (document.querySelector(".bell-badge")?.textContent ?? "") === expected, { timeout: 5000 }, text);
  // What the earlier steps caused (added to the board, the chat mention) is not under test.
  await apiSend("POST", "/notifications/read-all", {}, otherPage);
  await otherPage.reload();
  await otherPage.waitForSelector(".board-page");
  if (await readBadge()) problems.push(`notifications: unread badge "${await readBadge()}" after read-all`);

  const watchedCard = (await api(`/boards/${boardId}`)).cards.find((card) => card.title === "Ship it");
  const openedFront = await otherPage.waitForFunction(() => [...document.querySelectorAll(".card-front")].find((el) => el.textContent.includes("Ship it")));
  await openedFront.asElement().click();
  await otherPage.waitForSelector(".card-dialog");
  await otherPage.evaluate(() => [...document.querySelectorAll(".card-quick-actions .button")].find((el) => el.textContent.includes("Watch"))?.click());
  await otherPage.waitForFunction(() => [...document.querySelectorAll(".card-quick-actions .button")].some((el) => el.textContent.includes("Watching")), { timeout: 5000 });
  await otherPage.keyboard.press("Escape");
  await otherPage.waitForSelector(".card-dialog", { hidden: true });
  if (!(await otherPage.$('.card-front [title="You are watching this card"]'))) problems.push("notifications: no eye badge on the watched card");

  await apiSend("POST", `/cards/${watchedCard.id}/comments`, { body: "Is this ready to ship?" });
  try {
    await waitForBadge("1");
  } catch {
    problems.push(`notifications: the bell did not show 1 live (it shows "${await readBadge()}")`);
  }
  await otherPage.click(".bell-button");
  await otherPage.waitForSelector(".notification-entry.unread");
  const entryText = await otherPage.$eval(".notification-entry", (el) => el.textContent);
  if (!entryText.includes("Erin E2E") || !entryText.includes("commented on") || !entryText.includes("Ship it") || !entryText.includes("Sprint board")) {
    problems.push(`notifications: the entry reads "${entryText}"`);
  }
  await otherPage.screenshot({ path: `${shotsDir}/15-notifications-light.png` });
  await otherPage.click(".notification-main");
  await otherPage.waitForSelector(".card-dialog");
  if (!otherPage.url().endsWith(`/c/${watchedCard.id}`)) problems.push(`notifications: clicking an entry went to ${otherPage.url()}`);
  try {
    await waitForBadge("");
  } catch {
    problems.push(`notifications: the badge stays after clicking through ("${await readBadge()}")`);
  }
  await otherPage.keyboard.press("Escape");
  await otherPage.waitForSelector(".card-dialog", { hidden: true });

  await otherPage.click(".bell-button");
  await otherPage.waitForSelector(".notification-empty");
  await otherPage.screenshot({ path: `${shotsDir}/15b-notifications-empty-light.png` });
  await otherPage.keyboard.press("Escape");

  // Dark and phone layout with a read and an unread entry.
  await apiSend("PATCH", "/me", { theme: "dark" }, otherPage);
  await otherPage.reload();
  await otherPage.waitForSelector(".board-page");
  await apiSend("POST", `/cards/${watchedCard.id}/comments`, { body: "Second thoughts" });
  await waitForBadge("1");
  await otherPage.click(".bell-button");
  await otherPage.waitForSelector(".notification-entry.unread");
  await otherPage.click(".notification-header .icon-button");
  await otherPage.waitForSelector(".notification-menu");
  await otherPage.screenshot({ path: `${shotsDir}/15c-notifications-dark.png` });
  await otherPage.click(".notification-header .icon-button");
  await otherPage.click(".notification-header input");
  await otherPage.waitForSelector(".notification-entry:not(.unread)");
  await otherPage.setViewport({ width: 390, height: 780, isMobile: true, hasTouch: true });
  // Emulating a phone reloads the page.
  await otherPage.waitForSelector(".board-page");
  await otherPage.click(".bell-button");
  await otherPage.click(".notification-header input");
  await otherPage.waitForSelector(".notification-entry:not(.unread)");
  const panelWidth = await otherPage.$eval(".notification-panel", (el) => el.getBoundingClientRect().width);
  if (panelWidth < 390 - 40) problems.push(`notifications: the panel is ${panelWidth}px wide on a phone`);
  await otherPage.screenshot({ path: `${shotsDir}/15d-notifications-phone-dark.png` });
  await otherPage.setViewport({ width: 1280, height: 800 });
  await apiSend("PATCH", "/me", { theme: "system" }, otherPage);

  step("notifications page: grouped by day, filtered, live, read one by one, linked from the bell");
  const notificationsReturnUrl = otherPage.url();
  const unreadOnServer = () => otherPage.evaluate(async () => (await (await fetch("/api/notifications/unread-count")).json()).unread);
  const entryCount = (selector = "") => otherPage.$$eval(`.notifications-day .notification-entry${selector}`, (entries) => entries.length);
  const waitForEntries = (selector, count) =>
    otherPage.waitForFunction((selector, count) => document.querySelectorAll(`.notifications-day .notification-entry${selector}`).length === count, { timeout: 5000 }, selector, count);
  const pickGroup = (label) =>
    otherPage.evaluate((label) => [...document.querySelectorAll(".notifications-filters button")].find((el) => el.textContent === label)?.click(), label);

  await otherPage.click(".bell-button");
  await otherPage.waitForSelector(".notification-panel");
  await otherPage.evaluate(() => [...document.querySelectorAll(".notification-panel a")].find((el) => el.textContent === "View all")?.click());
  await otherPage.waitForSelector(".notifications-page .notifications-day .notification-entry");
  if (new URL(otherPage.url()).pathname !== "/settings/notifications") problems.push(`notifications page: "View all" went to ${otherPage.url()}`);
  if ((await otherPage.$eval(".notifications-day h2", (el) => el.textContent)) !== "Today") problems.push("notifications page: the newest day is not called Today");
  if ((await entryCount()) < 2 || (await entryCount(".unread")) !== 1) problems.push(`notifications page: ${await entryCount()} entries, ${await entryCount(".unread")} unread, expected the two comments with one unread`);
  await otherPage.screenshot({ path: `${shotsDir}/15e-notifications-page.png` });

  await pickGroup("Chat");
  await otherPage.waitForFunction(() => document.querySelector(".notifications-page")?.textContent.includes("Nothing here yet"), { timeout: 5000 });
  if (!(await otherPage.$eval(".notifications-page", (el) => el.textContent.includes("90 days")))) problems.push("notifications page: the empty state does not mention the 90 days");
  await pickGroup("Watched cards");
  await waitForEntries("", 2);
  await pickGroup("All");
  await otherPage.click(".notifications-toolbar input");
  await waitForEntries("", 1);
  await otherPage.click(".notifications-toolbar input");
  await waitForEntries("", 4);

  // A new notification arrives live; reading it one by one leaves the bell with the one unread entry the next step expects.
  await apiSend("POST", `/cards/${watchedCard.id}/comments`, { body: "Seen on the page" });
  await waitForEntries(".unread", 2);
  await otherPage.click(".notifications-day .notification-entry .icon-button");
  await waitForEntries(".unread", 1);
  await waitForBadge("1");
  if ((await unreadOnServer()) !== 1) problems.push("notifications page: marking one entry read did not reach the server");

  // A chat message reaches someone who asked for all of them, live, and is found under Chat.
  await apiSend("PATCH", "/me/notification-settings", { browser_chat_messages: true }, otherPage);
  await apiSend("POST", `/chat/channels/${sprintChannel.id}/messages`, { body: "Standup in five" });
  await waitForEntries(".unread", 2);
  await pickGroup("Chat");
  await waitForEntries("", 1);
  const chatEntry = await otherPage.$eval(".notifications-day .notification-entry", (el) => el.textContent);
  if (!chatEntry.includes("wrote in the chat of") || !chatEntry.includes("Standup in five")) problems.push(`notifications page: the chat entry reads "${chatEntry}"`);
  // Reading the channel in the chat (panel open) reads its notifications: the row and the badge follow.
  await waitForBadge("2");
  if (!(await otherPage.$(".chat-panel:not([hidden])"))) await otherPage.click(".chat-rail-button");
  await otherPage.waitForSelector(".chat-panel:not([hidden])");
  await otherPage.evaluate(() => [...document.querySelectorAll(".chat-channel")].find((el) => el.textContent.includes("Sprint board"))?.click());
  await waitForEntries(".unread", 0);
  await waitForBadge("1");
  await otherPage.click('.chat-panel [aria-label="Close chat"]');
  await apiSend("PATCH", "/me/notification-settings", { browser_chat_messages: false }, otherPage);
  await pickGroup("All");
  await waitForBadge("1");

  await otherPage.setViewport({ width: 390, height: 780, isMobile: true, hasTouch: true });
  await otherPage.waitForSelector(".notifications-page .notification-entry");
  const overflow = await otherPage.evaluate(() => document.documentElement.scrollWidth - window.innerWidth);
  if (overflow > 0) problems.push(`notifications page: scrolls sideways on a phone (${overflow}px)`);
  await otherPage.screenshot({ path: `${shotsDir}/15f-notifications-page-phone.png` });
  await otherPage.setViewport({ width: 1280, height: 800 });
  await otherPage.goto(notificationsReturnUrl);
  await otherPage.waitForSelector(".board-page");

  step("browser notifications: off until enabled, one tab shows them, another takes over");
  // Headless Chrome shows no system notifications; a stand-in records them. The browser context
  // is a secure one (127.0.0.1), so the app takes it for the real thing.
  const stubNotification = () => {
    window.__shown = [];
    window.Notification = class {
      static permission = "granted";
      static requestPermission = async () => "granted";
      constructor(title, options) {
        this.title = title;
        this.body = options.body;
        window.__shown.push(this);
      }
      close() {}
    };
  };
  const shownCount = (tab) => tab.evaluate(() => window.__shown.length);
  const commentOnWatched = (text) => apiSend("POST", `/cards/${watchedCard.id}/comments`, { body: text });
  await otherPage.evaluateOnNewDocument(stubNotification);
  await otherPage.reload();
  await otherPage.waitForSelector(".board-page");
  await commentOnWatched("Off by default");
  await waitForBadge("2");
  if ((await shownCount(otherPage)) !== 0) problems.push("browser notifications: shown although the user never turned them on");

  await apiSend("PATCH", "/me/notification-settings", { browser_notifications: true, browser_only_hidden: false }, otherPage);
  await otherPage.reload();
  await otherPage.waitForSelector(".board-page");
  const secondTab = await other.newPage();
  await secondTab.evaluateOnNewDocument(stubNotification);
  await secondTab.goto(otherPage.url());
  await secondTab.waitForSelector(".board-page");
  // The tabs load the settings and queue for the lock after the page is up.
  await new Promise((resolve) => setTimeout(resolve, 1000));
  await commentOnWatched("Shown once");
  // Which tab leads depends on who got the lock first. A tab behind another is not painted, so
  // the waits poll by time, not per animation frame.
  const tabsOfOther = [otherPage, secondTab];
  const hasShown = [false, false];
  try {
    await Promise.any(tabsOfOther.map((tab) => tab.waitForFunction(() => window.__shown.length > 0, { timeout: 8000, polling: 100 })));
  } catch {
    problems.push("browser notifications: no tab showed the notification");
  }
  await new Promise((resolve) => setTimeout(resolve, 1000));
  const counts = await Promise.all(tabsOfOther.map(shownCount));
  counts.forEach((count, i) => (hasShown[i] = count > 0));
  if (counts.join() !== "1,0" && counts.join() !== "0,1") problems.push(`browser notifications: the tabs showed ${counts.join(" and ")} notifications, not one in total`);
  const leader = tabsOfOther[hasShown[0] ? 0 : 1];
  const follower = tabsOfOther[hasShown[0] ? 1 : 0];
  const shown = await leader.evaluate(() => window.__shown.map((n) => `${n.title}: ${n.body}`));
  if (!shown[0]?.includes("Erin E2E: commented on Ship it")) problems.push(`browser notifications: the leader showed ${JSON.stringify(shown)}`);

  // The leader closes; the other tab takes the lock over.
  await leader.close();
  await new Promise((resolve) => setTimeout(resolve, 1000));
  await commentOnWatched("Shown by the new leader");
  try {
    await follower.waitForFunction(() => window.__shown.length > 0, { timeout: 8000, polling: 100 });
    await follower.evaluate(() => window.__shown[0].onclick());
    await follower.waitForSelector(".card-dialog");
    if (!follower.url().endsWith(`/c/${watchedCard.id}`)) problems.push(`browser notifications: clicking one went to ${follower.url()}`);
  } catch {
    problems.push("browser notifications: no tab took over after the leader closed");
  }

  await other.close();

  // Browsers allow six HTTP/1.1 connections per host. Each tab holds one live stream, so five
  // tabs leave one connection for everything else.
  step("five tabs in one browser: requests still get through");
  // Five pages load against one busy machine here; a stuck connection still shows as a timeout.
  const fiveTabsTimeout = 30000;
  const tabs = [];
  for (const path of [`/b/${boardId}`, `/b/${secret.id}`, "/", `/b/${boardId}`]) {
    const tab = await browser.newPage();
    await tab.setViewport({ width: 1280, height: 800 });
    tab.on("pageerror", (error) => problems.push(`tab pageerror: ${error.message}`));
    await tab.goto(`${baseUrl}${path}`);
    await tab.waitForSelector(path === "/" ? ".tile" : ".board-page", { timeout: fiveTabsTimeout });
    tabs.push(tab);
  }
  // The first tab is in the background: the default polling by animation frame would not run there.
  await tabs[0]
    .waitForSelector(".chat-panel:not([hidden]) .chat-editor", { timeout: fiveTabsTimeout, polling: "mutation" })
    .catch((error) => {
      if (!(error instanceof TimeoutError)) throw error;
      problems.push("five tabs: the chat panel is not open in the other tabs");
    });
  // Chrome throttles background tabs; the new tabs went in front of the first one.
  await page.bringToFront();
  try {
    await page.goto(`${baseUrl}/b/${boardId}`);
    // A locator retries when the board re-renders between finding the card and clicking it.
    await page.locator(".card-front").setTimeout(fiveTabsTimeout).click();
    await page.waitForSelector(".card-dialog", { timeout: fiveTabsTimeout });
    await page.type('.card-dialog textarea[aria-label="Write a comment"]', "Written with five tabs open");
    await clickText(".card-dialog button.primary", "Save");
    await page.waitForFunction(() => [...document.querySelectorAll(".comment")].some((comment) => comment.textContent.includes("Written with five tabs open")), { timeout: fiveTabsTimeout });
  } catch (error) {
    problems.push(`five tabs: the page stopped responding (${error.message})`);
  }
  await page.keyboard.press("Escape");
  await page.waitForSelector(".card-dialog", { hidden: true });

  step("back/forward cache: a restored board still gets live updates");
  await page.evaluate(() => {
    window.lanesBeforeLeaving = true;
  });
  await page.goto(`${baseUrl}/`);
  await page.waitForSelector(".tile");
  await page.goBack();
  await page.waitForSelector(".board-page");
  if (!(await page.evaluate(() => window.lanesBeforeLeaving))) problems.push("bfcache: the board was not restored from the back/forward cache");
  const restoredLists = (await api(`/boards/${boardId}`)).lists;
  await apiSend("POST", `/lists/${restoredLists[0].id}/cards`, { title: "After the round trip" }, tabs[2]);
  try {
    await page.waitForFunction(cardInList, { timeout: 5000 }, 0, "After the round trip");
  } catch (error) {
    problems.push(`bfcache: the restored board did not get the live update (${error.message})`);
  }
  for (const tab of tabs) await tab.close();

  step("visibility: every change asks, widening needs the title, going public the password too");
  const visibilityNow = async () => (await api(`/boards/${boardId}`)).board.visibility;
  const chooseInHeader = async (text) => {
    await page.click('.board-header [title="Change visibility"]');
    await clickText(".popover .menu-item", text);
    await page.waitForSelector(".confirm-dialog");
  };
  const confirmButton = ".confirm-dialog .dialog-footer button:last-of-type";
  const isConfirmDisabled = () => page.$eval(confirmButton, (button) => button.disabled);
  const finishDialog = async (label) => {
    await clickText(".confirm-dialog button", label);
    await page.waitForSelector(".confirm-dialog", { hidden: true });
    await sleep(300);
  };

  await chooseInHeader("Anyone with the link");
  const worldWarning = await page.$eval(".confirm-dialog", (dialog) => dialog.textContent);
  if (!worldWarning.includes("without logging in") || !worldWarning.includes("Sprint board")) problems.push(`visibility dialog text: ${worldWarning}`);
  if (!(await isConfirmDisabled())) problems.push("visibility: the button is enabled before the title and password are given");
  await page.type(".confirm-dialog input[aria-label='Board title']", "Sprint board");
  if (!(await isConfirmDisabled())) problems.push("visibility: going public is possible without the password");
  await page.type(".confirm-dialog input[type=password]", "correct horse battery");
  if (await isConfirmDisabled()) problems.push("visibility: the button stays disabled with title and password");
  await page.evaluate(() => document.querySelectorAll(".confirm-dialog input").forEach((input) => input.blur()));
  await shot("05s-visibility-confirm-light");
  await page.evaluate(() => (document.documentElement.dataset.theme = "dark"));
  await shot("08j-visibility-confirm-dark");
  await page.evaluate(() => (document.documentElement.dataset.theme = "light"));
  await page.keyboard.press("Escape");
  await page.waitForSelector(".confirm-dialog", { hidden: true });
  await sleep(300);
  if ((await visibilityNow()) !== "members") problems.push("visibility: cancelling the dialog still changed the board");

  // Switching to a touch viewport reloads the page, so the phone shot opens the dialog again.
  await switchViewport({ width: 390, height: 780, isMobile: true, hasTouch: true });
  await page.waitForSelector('.board-header [title="Change visibility"]');
  await page.click('.chat-panel [aria-label="Close chat"]'); // it covers the page on phones
  await chooseInHeader("Anyone with the link");
  await shot("09c-visibility-confirm-phone");
  await page.keyboard.press("Escape");
  await switchViewport({ width: 1280, height: 800 });
  await page.waitForSelector('.board-header [title="Change visibility"]');

  await chooseInHeader("Public: everybody with an account");
  if (await page.$(".confirm-dialog input[type=password]")) problems.push("visibility: the instance dialog asks for a password");
  await page.type(".confirm-dialog input", "Sprint board");
  await finishDialog("Show to everyone on this instance");
  if ((await visibilityNow()) !== "instance") problems.push("visibility: confirming with the title did not widen the board to the instance");

  await chooseInHeader("Anyone with the link");
  await page.type(".confirm-dialog input[aria-label='Board title']", "Sprint board");
  await page.type(".confirm-dialog input[type=password]", "not my password");
  isForbiddenExpected = true;
  await page.click(confirmButton);
  await page.waitForSelector(".confirm-dialog .form-error");
  isForbiddenExpected = false;
  if ((await visibilityNow()) !== "instance") problems.push("visibility: a wrong password changed the board");
  await page.$eval(".confirm-dialog input[type=password]", (input) => input.select());
  await page.type(".confirm-dialog input[type=password]", "correct horse battery");
  await finishDialog("Make public");
  if ((await visibilityNow()) !== "world") problems.push("visibility: title and password did not make the board public");

  await chooseInHeader("People and teams");
  if (await page.$(".confirm-dialog input")) problems.push("visibility: narrowing asks for typing");
  if (!(await page.$eval(".confirm-dialog", (dialog) => dialog.textContent.includes("no longer see")))) problems.push("visibility: narrowing does not say who loses access");
  await finishDialog("Limit to members");
  if ((await visibilityNow()) !== "members") problems.push("visibility: confirming the narrowing did not change the board");

  await openBoardSettings("owner");
  await page.select(".settings-page select", "instance"); // the first select of the page is the visibility
  await page.waitForSelector(".confirm-dialog");
  await page.keyboard.press("Escape");
  await page.waitForSelector(".confirm-dialog", { hidden: true });
  if ((await page.$eval(".settings-page select", (select) => select.value)) !== "members" || !(await page.$(".settings-page"))) {
    problems.push("visibility: Escape on the confirm dialog did not leave the settings select on the old value");
  }
  await page.select(".settings-page select", "world");
  await page.waitForSelector(".confirm-dialog");
  await page.type(".confirm-dialog input[aria-label='Board title']", "Sprint board");
  await page.type(".confirm-dialog input[type=password]", "correct horse battery");
  await finishDialog("Make public");
  if ((await visibilityNow()) !== "world") problems.push("visibility: confirming from the settings did not make the board public");
  await closeBoardSettings();

  step("world board while logged out");
  await sleep(300);
  const anonymous = await browser.createBrowserContext();
  const anonymousPage = await anonymous.newPage();
  await anonymousPage.setViewport({ width: 1280, height: 800 });
  await anonymousPage.goto(`${baseUrl}/b/${boardId}`);
  await anonymousPage.waitForSelector(".board-page");
  await sleep(400);
  const loginLink = await anonymousPage.$(".topbar a.button");
  if (!loginLink) problems.push("logged-out visitor does not get a Log in button");
  if ((await anonymousPage.$$(".composer-open")).length) problems.push("logged-out visitor sees composers");
  if (!(await anonymousPage.content()).includes("You can read this board but not change it")) problems.push("logged-out visitor gets no read-only notice");
  if ((await anonymousPage.$$('[aria-label="Board menu"], [aria-label="Star board"]')).length) problems.push("logged-out visitor sees the board menu or the star");
  // Readers have no board settings: the address leads back to the board.
  await anonymousPage.goto(`${baseUrl}/b/${boardId}/settings/owner`);
  await anonymousPage.waitForFunction((boardId) => location.pathname === `/b/${boardId}`, {}, boardId);
  await anonymousPage.screenshot({ path: `${shotsDir}/05e-world-light.png` });
  await anonymousPage.click(".card-front");
  await anonymousPage.waitForSelector(".card-dialog");
  if ((await anonymousPage.$$(".card-dialog .composer-open, .card-dialog textarea")).length) problems.push("logged-out visitor can edit a card");
  await anonymousPage.screenshot({ path: `${shotsDir}/05e-world-card-light.png` });
  await anonymousPage.keyboard.press("Escape");
  await anonymousPage.emulateMediaFeatures([{ name: "prefers-color-scheme", value: "dark" }]);
  await sleep(300);
  await anonymousPage.screenshot({ path: `${shotsDir}/05e-world-dark.png` });
  await anonymousPage.setViewport({ width: 390, height: 780, isMobile: true, hasTouch: true });
  await sleep(300);
  await anonymousPage.screenshot({ path: `${shotsDir}/05e-world-phone-dark.png` });
  await anonymous.close();

  step("board ownership: a viewer reads, an editor shares the owner's rights but not the owner-only settings");
  const newMember = async (name, role) => {
    const context = await browser.createBrowserContext();
    const memberPage = await context.newPage();
    await memberPage.setViewport({ width: 1280, height: 800 });
    memberPage.on("pageerror", (error) => problems.push(`${name} pageerror: ${error.message}`));
    await memberPage.goto(`${baseUrl}/register`);
    await memberPage.waitForSelector('input[autocomplete="name"]');
    await memberPage.type('input[autocomplete="name"]', name);
    await memberPage.type('input[type="email"]', `${role}-${unique}@example.com`);
    await memberPage.type('input[type="password"]', "correct horse battery");
    await memberPage.click("button.primary");
    await memberPage.waitForSelector(".topbar .avatar");
    await apiSend("POST", `/boards/${boardId}/members`, { email: `${role}-${unique}@example.com`, role });
    await memberPage.goto(`${baseUrl}/b/${boardId}`);
    await memberPage.waitForSelector(".board-page");
    return { context, memberPage };
  };
  const openSettings = async (target) => {
    await target.waitForSelector('[aria-label="Board menu"]');
    await target.click('[aria-label="Board menu"]');
    await target.waitForSelector(".settings-page");
  };
  // The owner-only controls sit on three pages; the last one visited is the owner page, which the shots show.
  const ownerOnlyState = async (target) => {
    await goToBoardSettingsPage("danger", target);
    const deleteDisabled = await target.evaluate(() => [...document.querySelectorAll(".settings-page button")].find((el) => el.textContent.includes("Delete board"))?.disabled);
    await goToBoardSettingsPage("people", target);
    const hasAddPerson = await target.evaluate(() => Boolean(document.querySelector('.settings-page input[aria-label="Search people"]')));
    await goToBoardSettingsPage("owner", target);
    return target.evaluate((rest) => {
      const visibility = [...document.querySelectorAll(".settings-page label")].find((label) => label.textContent.includes("Visibility"))?.querySelector("select");
      const button = (text) => [...document.querySelectorAll(".settings-page button")].find((el) => el.textContent.includes(text));
      return {
        ...rest,
        visibilityDisabled: visibility?.disabled,
        transferDisabled: button("Transfer ownership")?.disabled,
        note: document.querySelector(".settings-page")?.textContent.includes("Only the board owner can change this"),
      };
    }, { deleteDisabled, hasAddPerson });
  };

  const viewer = await newMember("Vera Viewer", "viewer");
  if ((await viewer.memberPage.$$(".composer-open, .add-list")).length) problems.push("a viewer sees composers");
  await shot("05f-owner-board-light");
  await viewer.memberPage.screenshot({ path: `${shotsDir}/05f-viewer-board-light.png` });
  await openSettings(viewer.memberPage);
  const viewerState = await ownerOnlyState(viewer.memberPage);
  if (!viewerState.visibilityDisabled || !viewerState.transferDisabled || !viewerState.note || viewerState.hasAddPerson) problems.push(`viewer's board settings: ${JSON.stringify(viewerState)}`);
  await viewer.memberPage.screenshot({ path: `${shotsDir}/05f-viewer-settings-light.png` });
  await viewer.memberPage.emulateMediaFeatures([{ name: "prefers-color-scheme", value: "dark" }]);
  await sleep(300);
  await viewer.memberPage.screenshot({ path: `${shotsDir}/05f-viewer-settings-dark.png` });
  await viewer.memberPage.setViewport({ width: 390, height: 780, isMobile: true, hasTouch: true });
  await sleep(300);
  await viewer.memberPage.screenshot({ path: `${shotsDir}/05f-viewer-settings-phone-dark.png` });
  await viewer.context.close();

  const editor = await newMember("Eddie Editor", "editor");
  await openSettings(editor.memberPage);
  const editorState = await ownerOnlyState(editor.memberPage);
  if (!editorState.visibilityDisabled || !editorState.transferDisabled || !editorState.deleteDisabled || !editorState.note || !editorState.hasAddPerson) {
    problems.push(`editor's board settings: ${JSON.stringify(editorState)}`);
  }
  await editor.memberPage.screenshot({ path: `${shotsDir}/05g-editor-settings-light.png` });
  await editor.memberPage.emulateMediaFeatures([{ name: "prefers-color-scheme", value: "dark" }]);
  await sleep(300);
  await editor.memberPage.screenshot({ path: `${shotsDir}/05g-editor-settings-dark.png` });
  await editor.memberPage.setViewport({ width: 390, height: 780, isMobile: true, hasTouch: true });
  await sleep(300);
  await editor.memberPage.screenshot({ path: `${shotsDir}/05g-editor-settings-phone-dark.png` });
  await editor.context.close();

  await openBoardSettings("owner");
  const ownerState = await ownerOnlyState(page);
  if (ownerState.visibilityDisabled || ownerState.transferDisabled || ownerState.deleteDisabled || ownerState.note) problems.push(`owner's board settings: ${JSON.stringify(ownerState)}`);
  await shot("05h-owner-settings-light");
  await closeBoardSettings();
  // The board menu opens the first page this role has, and a close button leads back to the board.
  await page.click('[aria-label="Board menu"]');
  await page.waitForFunction(() => location.pathname.endsWith("/settings/background"));
  await closeBoardSettings();

  step("board layout: slim header, members popover, long words stay inside the card");
  const layoutLists = (await api(`/boards/${boardId}`)).lists;
  await apiSend("POST", `/lists/${layoutLists[0].id}/cards`, { title: `Unbroken${"x".repeat(80)}` });
  await page.reload();
  await page.waitForSelector(".board-members .avatar");
  if (await page.$(".chat-panel:not([hidden])")) await closeChat(page);
  const overflowing = await page.$$eval(".card-front", (cards) => cards.filter((card) => card.scrollWidth > card.clientWidth).length);
  if (overflowing) problems.push(`board layout: ${overflowing} card fronts overflow horizontally`);
  await page.waitForSelector(".list-count", { timeout: 5000 }).catch(() => problems.push("board layout: lists show no card count"));
  await shot("16-board-layout-light");
  await page.click(".board-members-button");
  await page.waitForSelector(".members-popover");
  if (!(await page.$$eval(".members-popover .member-row", (rows) => rows.length >= 3))) problems.push("board layout: the members popover misses the members");
  await shot("16-board-members-popover-light");
  await clickText(".members-popover button", "Manage members");
  await page.waitForFunction(() => location.pathname.endsWith("/settings/people"));
  await closeBoardSettings();
  await page.emulateMediaFeatures([{ name: "prefers-color-scheme", value: "dark" }]);
  await sleep(300);
  await shot("16-board-layout-dark");
  await page.click(".board-members-button");
  await page.waitForSelector(".members-popover");
  await shot("16-board-members-popover-dark");
  await page.keyboard.press("Escape");
  await page.setViewport({ width: 390, height: 780, isMobile: true, hasTouch: true });
  await sleep(300);
  const headerHeight = await page.$eval(".board-header", (el) => el.getBoundingClientRect().height);
  if (headerHeight > 56) problems.push(`board layout: the header wraps on a phone (${headerHeight}px high)`);
  if (await page.$eval(".board-members", (el) => getComputedStyle(el).display !== "none")) problems.push("board layout: the member row shows next to the profile button on a phone");
  await shot("16-board-layout-phone-dark");
  await page.emulateMediaFeatures([{ name: "prefers-color-scheme", value: "light" }]);
  await page.setViewport({ width: 1280, height: 800 });

  step("link types tab of the server settings");
  // The viewport change reloads the page; the locator waits for the button and clicks again if it is gone.
  await page.locator(".topbar .avatar-button").click();
  await clickText(".popover .menu-item", "Server settings");
  await page.waitForSelector(".settings-nav");
  await goToSettingsPage("/admin/link-types");
  await page.waitForSelector(".link-type-row");
  if ((await page.$$(".link-type-row")).length !== 3) problems.push("link types: the seeded types are not listed");
  await shot("05i-link-types-light");

  step("single sign-on tab: the setup guides");
  await goToSettingsPage("/admin/sso");
  await page.waitForSelector(".setup-guide");
  const guideCount = (await page.$$(".setup-guide")).length;
  if (guideCount !== 3) problems.push(`single sign-on tab: ${guideCount} setup guides, want 3`);
  await page.$$eval(".setup-guide", (guides) => guides.forEach((guide) => (guide.open = true)));
  const redirectShown = await page.$$eval(".setup-guide code", (codes) => codes.some((code) => code.textContent?.endsWith("/api/auth/oidc/callback")));
  if (!redirectShown) problems.push("single sign-on tab: the guides do not show the redirect address");
  await shot("05j-sso-guides-light");

  step("templates: mark a board, create a board from it, add a card from a template card");
  const kit = await apiSend("POST", "/boards", { title: "Retro kit" });
  const kitList = await apiSend("POST", `/boards/${kit.id}/lists`, { title: "Ideas" });
  const kitCard = await apiSend("POST", `/lists/${kitList.id}/cards`, { title: "Retro notes" });
  await apiSend("PATCH", `/cards/${kitCard.id}`, { description: "What went well?", is_template: true });
  await page.goto(`${baseUrl}/b/${kit.id}`);
  await page.waitForSelector(".board-page");
  await openBoardSettings("owner");
  await clickText(".settings-page .switch-row", "Use as a template");
  await closeBoardSettings();
  await page.waitForFunction(() => document.querySelector(".board-template-badge"));
  await page.goto(`${baseUrl}/`);
  await page.waitForSelector(".home-section .tile");
  const templateTiles = await page.$$eval(".home-section", (sections) =>
    sections.filter((section) => section.querySelector("h2")?.textContent === "Templates").flatMap((section) => [...section.querySelectorAll(".tile-title")].map((tile) => tile.textContent)),
  );
  if (templateTiles.length !== 1 || !templateTiles[0].includes("Retro kit")) problems.push(`templates: the Templates section lists ${JSON.stringify(templateTiles)}`);
  await clickText(".tile-create", "Create new board");
  await page.waitForSelector(`.dialog option[value="${kit.id}"]`);
  await page.select(".dialog select", kit.id);
  await shot("05k-template-picker");
  await page.click(".dialog button.primary");
  await page.waitForFunction((kitId) => location.pathname.startsWith("/b/") && !location.pathname.includes(kitId), {}, kit.id);
  await page.waitForSelector(".card-front");
  const copiedCards = await page.$$eval(".card-front .card-title", (titles) => titles.map((title) => title.textContent));
  if (copiedCards.length !== 1 || copiedCards[0] !== "Retro notes") problems.push(`templates: the copy has the cards ${JSON.stringify(copiedCards)}`);
  await clickText(".list-footer button", "From template…");
  await clickText(".popover .menu-item", "Retro notes");
  await page.waitForFunction(() => document.querySelectorAll(".card-front").length === 2);

  step("home page");
  await page.goto(`${baseUrl}/`);
  await page.waitForSelector(".tile");
  await shot("05f-home-light");

  step("server settings: invite mode, an invite link for the team, a new user registers with it");
  await page.click(".topbar .avatar-button");
  await clickText(".popover .menu-item", "Server settings");
  // The server settings open on the Overview.
  await page.waitForSelector(".overview-list");
  await goToSettingsPage("/admin/general");
  await page.waitForSelector(".mode-option");
  await shot("05g-admin-general-light");
  await page.setViewport({ width: 1280, height: 1400 });
  await page.screenshot({ path: `${shotsDir}/05g-admin-general-build-light.png` });
  await page.setViewport({ width: 1280, height: 800 });
  await clickText(".mode-option", "Invite only");
  await sleep(400);
  if ((await api("/admin/settings")).registration_mode !== "invite") problems.push("admin: the registration mode was not saved");
  // The default colour theme (Ocean) is worn by whoever picked none, here the admin.
  await page.select('select[aria-label="Preset theme"]', "ocean");
  await waitForTopbar("rgb(15, 61, 76)");
  if ((await api("/admin/settings")).default_color_theme !== "ocean") problems.push("admin: the default colour theme was not saved");
  await goToSettingsPage("/admin/overview");
  await page.waitForSelector(".overview-list");
  if (!(await page.$eval(".overview-list", (el) => el.textContent)).includes("deactivated")) problems.push("admin: the overview does not show the users");
  await goToSettingsPage("/admin/users");
  await page.waitForSelector(".invite-form select");
  await page.select(".invite-form select", (await api("/teams"))[0].id);
  await clickText(".invite-form button", "Create link");
  await page.waitForSelector('input[aria-label="Invite link"]');
  const inviteLink = await page.$eval('input[aria-label="Invite link"]', (input) => input.value);
  await page.waitForSelector(".member-row");
  await shot("05h-admin-invites-light");

  const invited = await browser.createBrowserContext();
  const invitedPage = await invited.newPage();
  await invitedPage.setViewport({ width: 1280, height: 800 });
  invitedPage.on("pageerror", (error) => problems.push(`invited pageerror: ${error.message}`));
  await invitedPage.goto(`${baseUrl}/register`);
  await invitedPage.waitForSelector(".auth-card");
  if (!(await invitedPage.$eval(".auth-card", (el) => el.textContent)).includes("Registration is not open")) problems.push("register without a link in invite mode does not explain itself");
  await invitedPage.screenshot({ path: `${shotsDir}/05i-register-closed.png` });
  await invitedPage.goto(inviteLink);
  await invitedPage.waitForSelector(".invite-banner");
  if (!(await invitedPage.$eval(".invite-banner", (el) => el.textContent)).includes("Platform")) problems.push("register page does not show the invited team");
  await invitedPage.type('input[autocomplete="name"]', "Ines Invited");
  await invitedPage.type('input[type="email"]', `invited-${unique}@example.com`);
  await invitedPage.type('input[type="password"]', "correct horse battery");
  await invitedPage.screenshot({ path: `${shotsDir}/05j-register-invited.png` });
  await invitedPage.click("button.primary");
  await invitedPage.waitForSelector(".topbar .avatar");
  if ((await invitedPage.$eval(".topbar", (bar) => getComputedStyle(bar).backgroundColor)) !== "rgb(15, 61, 76)") problems.push("themes: a new user does not get the instance's default colour theme");
  const invitedTeams = await invitedPage.evaluate(async () => (await fetch("/api/teams")).json());
  if (!invitedTeams.some((team) => team.name === "Platform")) problems.push("the invited user did not join the team");
  await apiSend("POST", "/boards", { title: "Ines private plans" }, invitedPage);
  await invited.close();
  await goToSettingsPage("/admin/general");
  await page.waitForSelector('select[aria-label="Preset theme"]');
  await page.select('select[aria-label="Preset theme"]', "");
  await sleep(500);
  if ((await api("/admin/settings")).default_color_theme !== "") problems.push("admin: the default colour theme was not reset");

  step("admin creates a user who must change the password");
  await goToSettingsPage("/admin/users");
  await page.waitForSelector(".user-row");
  await page.type('.invite-form input:not([type])', "Carl Created");
  await page.type('.invite-form input[type="email"]', `created-${unique}@example.com`);
  await page.type('.invite-form input[autocomplete="off"]', "temporary-pass");
  await clickText(".invite-form button", "Create user");
  await sleep(600);
  await shot("05k-admin-users-light");
  const created = await browser.createBrowserContext();
  const createdPage = await created.newPage();
  await createdPage.setViewport({ width: 1280, height: 800 });
  createdPage.on("pageerror", (error) => problems.push(`created pageerror: ${error.message}`));
  await createdPage.goto(`${baseUrl}/login`);
  await createdPage.type('input[type="email"]', `created-${unique}@example.com`);
  await createdPage.type('input[type="password"]', "temporary-pass");
  await createdPage.click("button.primary");
  await createdPage.waitForSelector('input[autocomplete="new-password"]');
  await createdPage.screenshot({ path: `${shotsDir}/05l-forced-password-change.png` });
  await createdPage.type('input[autocomplete="current-password"]', "temporary-pass");
  await createdPage.type('input[autocomplete="new-password"]', "my own new password");
  await createdPage.click("button.primary");
  await createdPage.waitForSelector(".topbar .avatar");
  await created.close();

  step("admin email settings and the password reset pages");
  await goToSettingsPage("/admin/email");
  await page.waitForSelector('input[placeholder="smtp.example.com"]');
  await shot("05m-admin-email-light");
  const forgotPage = await browser.newPage();
  forgotPage.on("pageerror", (error) => problems.push(`forgot pageerror: ${error.message}`));
  await forgotPage.goto(`${baseUrl}/forgot-password`);
  await forgotPage.waitForSelector('input[type="email"]');
  await forgotPage.screenshot({ path: `${shotsDir}/05n-forgot-password.png` });
  await forgotPage.goto(`${baseUrl}/reset-password?token=not-a-real-token`);
  await forgotPage.waitForSelector('input[autocomplete="new-password"]');
  await forgotPage.type('input[autocomplete="new-password"]', "a brand new password");
  await forgotPage.click("button.primary");
  await forgotPage.waitForSelector(".form-error");
  await forgotPage.screenshot({ path: `${shotsDir}/05o-reset-password-invalid.png` });
  await forgotPage.close();

  step("admin single sign-on settings: providers fixed by the environment, the secret is write-only");
  // The stack sets the providers in the environment (see run.sh), so their fields are fixed; only
  // the generic provider's secret is stored here.
  await goToSettingsPage("/admin/sso");
  await page.waitForSelector(".admin-section");
  if ((await page.$$(".admin-section")).length !== 3) problems.push("single sign-on tab: want a form for each of the three providers");
  if (!(await page.$eval('input[placeholder="https://id.example.com/realms/main"]', (el) => el.disabled))) problems.push("single sign-on tab: the issuer from the environment can be edited");
  await page.type('.admin-section input[type="password"]', "e2e-secret");
  await clickText(".admin-section button", "Save");
  await page.waitForSelector(".form-ok");
  const oidcSettings = await api("/admin/settings");
  if (!oidcSettings.oidc_enabled || !oidcSettings.google_enabled || !oidcSettings.github_enabled) problems.push("admin: a configured login provider is not enabled");
  if (!oidcSettings.oidc_client_secret_set || JSON.stringify(oidcSettings).includes("e2e-secret")) problems.push("admin: the single sign-on secret was not saved, or is shown");
  await shot("05s-admin-sso-light");
  await apiSend("PATCH", "/admin/settings", { oidc_client_secret: "" });

  step("admin audit log tab lists the setting changes, without secrets");
  await page.goto(`${baseUrl}/admin`);
  await page.waitForSelector(".settings-nav");
  await goToSettingsPage("/admin/audit-log");
  await page.waitForSelector(".admin-audit tbody tr");
  const auditText = await page.$eval(".admin-audit tbody", (el) => el.textContent);
  if (!auditText.includes("setting.changed") || !auditText.includes("oidc_client_secret")) problems.push("audit log: the tab does not list the recent setting changes");
  if (auditText.includes("e2e-secret")) problems.push("audit log: a secret is shown");
  await shot("05t-admin-audit-light");

  step("server settings: /admin opens the overview, the close button leaves them");
  await page.goto(`${baseUrl}/admin`);
  await page.waitForFunction(() => location.pathname === "/admin/overview");
  await page.click(".settings-close");
  await page.waitForFunction(() => !location.pathname.startsWith("/admin"));

  step("settings shell: personal, server and board settings look alike, light and dark, desktop and phone");
  const shellPages = [
    ["personal", "/settings/preferences"],
    ["server", "/admin/general"],
    ["board", `/b/${boardId}/settings/people`],
  ];
  const shootShellPages = async (size) => {
    for (const [name, path] of shellPages) {
      await page.goto(`${baseUrl}${path}`);
      await page.waitForSelector(".settings-page h1");
      for (const theme of ["light", "dark"]) {
        await page.evaluate((theme) => (document.documentElement.dataset.theme = theme), theme);
        await shot(`17-settings-shell-${name}-${theme}-${size}`);
      }
      await page.evaluate(() => (document.documentElement.dataset.theme = "light"));
    }
  };
  await shootShellPages("desktop");
  await switchViewport({ width: 390, height: 780, isMobile: true, hasTouch: true });
  await shootShellPages("phone");
  await switchViewport({ width: 1280, height: 800 });

  step("admin boards tab: find a board, archive and restore it, join it");
  await page.goto(`${baseUrl}/admin`);
  await page.waitForSelector(".settings-nav");
  await goToSettingsPage("/admin/boards");
  await page.waitForSelector(".admin-boards tbody tr");
  await filterBoardsByUser("Ines", "05r-admin-boards-picker-light");
  await shot("05p-admin-boards-light");
  await page.click('button[aria-label="Clear user filter"]');
  await page.type('.board-filters input[type="search"]', "Ines");
  await page.waitForFunction(() => document.querySelectorAll(".admin-boards tbody tr").length === 1);
  const rowAction = async (text) => {
    await page.click(".admin-boards tbody tr .board-actions-cell button");
    await clickText(".popover .menu-item", text);
  };
  await rowAction("Archive");
  await page.waitForSelector(".admin-boards tbody tr.archived");
  await rowAction("Restore");
  // tbody only: the header row is never "archived" and would match at once.
  await page.waitForSelector(".admin-boards tbody tr:not(.archived)");
  if ((await api("/admin/boards?q=Ines")).boards[0].archived) problems.push("admin boards: restore did not stick");
  await rowAction("Join as editor");
  await page.waitForSelector(".dialog");
  await shot("05q-admin-board-join-light");
  await clickText(".dialog button", "Join board");
  await page.waitForSelector(".dialog", { hidden: true });
  await page.click(".admin-boards tbody tr .board-actions-cell button");
  await page.waitForSelector(".popover a.menu-item");
  await page.keyboard.press("Escape");
  const joinedBoard = (await api("/admin/boards?q=Ines")).boards[0];
  if (!joinedBoard.is_member || (await api(`/boards/${joinedBoard.id}`)).my_role !== "editor") problems.push("admin boards: join did not give access");

  step("link previews");
  const previewSite = await startPreviewSite();
  // Previews are fetched by the server: the browser must never contact the linked site.
  page.on("request", (request) => {
    if (request.url().startsWith(previewSite.url)) problems.push(`link previews: the browser requested ${request.url()}`);
  });
  const previewBoard = await apiSend("POST", "/boards", { title: "Link previews" });
  const previewList = await apiSend("POST", `/boards/${previewBoard.id}/lists`, { title: "Reading" });
  await apiSend("POST", `/lists/${previewList.id}/cards`, { title: `${previewSite.url}/mandarin-duck` });
  const keyboardCard = await apiSend("POST", `/lists/${previewList.id}/cards`, { title: "Keyboards to try" });
  await apiSend("PATCH", `/cards/${keyboardCard.id}`, { description: `Compare ${previewSite.url}/keyboard with the duck: ${previewSite.url}/mandarin-duck` });
  const showLinkPreviews = async (name) => {
    await page.goto(`${baseUrl}/b/${previewBoard.id}`);
    await page.waitForSelector(".card-front .link-preview.compact");
    await page.waitForFunction(() => document.querySelectorAll(".card-front .link-preview.compact").length === 2);
    await sleep(300);
    if (await page.$(".chat-panel:not([hidden])")) await closeChat(page);
    await shot(`12-link-preview-board-${name}`);
    await (await cardFrontWithTitle("Keyboards to try")).click();
    await page.waitForSelector(".card-dialog .link-preview.large");
    await sleep(300);
    await shot(`12-link-preview-card-${name}`);
    await page.keyboard.press("Escape");
  };
  await showLinkPreviews("light");
  const fronts = await page.$$eval(".card-front", (cards) => cards.map((card) => card.textContent));
  if (!fronts[0].includes("Mandarin Duck") || fronts[0].includes("http")) problems.push(`link previews: the address-only title is not replaced: ${fronts[0]}`);
  const largeLink = await (async () => {
    await (await cardFrontWithTitle("Keyboards to try")).click();
    await page.waitForSelector(".card-dialog .link-preview.large");
    return page.$$eval(".card-dialog a.link-preview", (links) => links.map((link) => [link.target, link.rel, link.href]));
  })();
  if (largeLink.length !== 2 || largeLink.some(([target, rel]) => target !== "_blank" || rel !== "noopener noreferrer")) problems.push(`link previews: links ${JSON.stringify(largeLink)}`);
  await page.keyboard.press("Escape");
  const turnedOff = await apiSend("PATCH", "/admin/settings", { link_previews_enabled: false });
  await page.goto(`${baseUrl}/b/${previewBoard.id}`);
  await page.waitForSelector(".card-front");
  if (turnedOff.link_previews_enabled !== false || (await page.$(".link-preview"))) problems.push("link previews: still shown with the setting off");
  await apiSend("PATCH", "/admin/settings", { link_previews_enabled: true });

  step("phone width, light");
  await page.setViewport({ width: 390, height: 780, isMobile: true, hasTouch: true });
  await page.goto(`${baseUrl}/b/${boardId}`);
  await page.waitForSelector(".card-front");
  await shot("08z-board-phone-light");
  if (await page.$(".chat-panel:not([hidden])")) await closeChat(page); // on phones it covers the board
  await page.click(".card-front");
  await page.waitForSelector(".card-dialog");
  await shot("08z2-card-phone-light");
  await page.keyboard.press("Escape");
  await page.setViewport({ width: 1280, height: 800 });

  step("import page in light");
  await openTrelloImport();
  await mapFirstTrelloMemberToErin();
  await shot("06a-import-trello-light");
  step("account import in light");
  await trelloAccountScreens("light", { width: 1280, height: 1500 });
  await page.goto(`${baseUrl}/b/${boardId}`);
  await page.waitForSelector(".card-front");

  step("API tokens: a session that did not confirm its password is asked for it");
  const freshContext = await browser.createBrowserContext();
  const freshPage = await freshContext.newPage();
  await freshPage.setViewport({ width: 1280, height: 800 });
  await freshPage.goto(baseUrl);
  await freshPage.evaluate(async (address) => {
    await fetch("/api/auth/login", {
      method: "POST",
      headers: { "Content-Type": "application/json", "X-Requested-With": "lanes" },
      body: JSON.stringify({ email: address, password: "correct horse battery" }),
    });
  }, email);
  await freshPage.goto(baseUrl);
  await freshPage.waitForSelector(".topbar .avatar-button");
  await openSettingsPage("/settings/applications", freshPage);
  await freshPage.waitForSelector("#api-tokens");
  await freshPage.type('#api-tokens input[aria-label="Token name"]', "needs the password");
  await freshPage.click("#api-tokens form .button");
  await freshPage.waitForSelector(".confirm-dialog input[type=password]");
  await freshPage.screenshot({ path: `${shotsDir}/06d-password-prompt-light.png` });
  await freshPage.keyboard.press("Escape");
  await freshPage.waitForSelector(".confirm-dialog", { hidden: true });
  if (!(await freshPage.$("#api-tokens"))) problems.push("password prompt: Escape also left the settings page under it");
  await freshPage.click("#api-tokens form .button");
  await freshPage.waitForSelector(".confirm-dialog input[type=password]");
  await freshPage.type(".confirm-dialog input[type=password]", "correct horse battery");
  await clickText(".confirm-dialog button", "Confirm", freshPage);
  await freshPage.waitForSelector('#api-tokens input[aria-label="New API token"]');
  await clickText("#api-tokens .member-row button", "Revoke", freshPage);
  await clickText(".confirm-dialog button", "Revoke token", freshPage);
  await freshPage.waitForSelector("#api-tokens .member-row", { hidden: true });
  await freshContext.close();

  step("server settings: saving the SMTP host asks for the password");
  const adminContext = await browser.createBrowserContext();
  const adminPage = await adminContext.newPage();
  await adminPage.setViewport({ width: 1280, height: 800 });
  await adminPage.goto(baseUrl);
  await adminPage.evaluate(async (address) => {
    await fetch("/api/auth/login", {
      method: "POST",
      headers: { "Content-Type": "application/json", "X-Requested-With": "lanes" },
      body: JSON.stringify({ email: address, password: "correct horse battery" }),
    });
  }, email);
  await adminPage.goto(`${baseUrl}/admin`);
  await adminPage.waitForSelector(".settings-nav");
  await goToSettingsPage("/admin/email", adminPage);
  await adminPage.waitForSelector('input[placeholder="smtp.example.com"]');
  await adminPage.type('input[placeholder="smtp.example.com"]', "smtp.example.com");
  await clickText("form .button.primary", "Save", adminPage);
  await adminPage.waitForSelector(".confirm-dialog input[type=password]");
  await adminPage.type(".confirm-dialog input[type=password]", "correct horse battery");
  await clickText(".confirm-dialog button", "Confirm", adminPage);
  await adminPage.waitForSelector(".confirm-dialog", { hidden: true });
  await sleep(500);
  if ((await api("/admin/settings")).smtp_host !== "smtp.example.com") problems.push("admin: the SMTP host was not saved after the password prompt");
  await adminContext.close();

  step("API tokens: create in the profile, use with fetch, revoke, 401");
  const openProfile = async () => {
    await openSettingsPage("/settings/applications");
    await page.waitForSelector("#api-tokens");
  };
  const showTokens = () => page.$eval("#api-tokens", (el) => el.scrollIntoView({ block: "end" }));
  const apiStatus = async (token) => (await fetch(`${baseUrl}/api/boards`, { headers: { Authorization: `Bearer ${token}` } })).status;
  await openProfile();
  await typeInto('#api-tokens input[aria-label="Token name"]', "e2e agent");
  await page.click("#api-tokens form .button");
  await page.waitForSelector('#api-tokens input[aria-label="New API token"]');
  const apiToken = await page.$eval('#api-tokens input[aria-label="New API token"]', (input) => input.value);
  if (!apiToken.startsWith("lanes_")) problems.push(`API token has a wrong format: ${apiToken}`);
  await page.waitForSelector("#api-tokens .member-row");
  await showTokens();
  await shot("06c-api-tokens-light");
  if ((await apiStatus(apiToken)) !== 200) problems.push("API token did not work against /api/boards");
  await page.setViewport({ width: 390, height: 780, isMobile: true, hasTouch: true });
  await page.waitForSelector(".topbar .avatar-button");
  await openProfile();
  await showTokens();
  await shot("06c-api-tokens-phone");
  await page.setViewport({ width: 1280, height: 800 });
  await page.waitForSelector(".topbar .avatar-button");
  await openSettingsPage("/settings/preferences");
  await clickText(".settings-page .segmented button", "Dark");
  await goToSettingsPage("/settings/applications");
  await sleep(300);
  await showTokens();
  await shot("06c-api-tokens-dark");
  await goToSettingsPage("/settings/preferences");
  await clickText(".settings-page .segmented button", "Light");
  await goToSettingsPage("/settings/applications");
  await sleep(300);
  await clickText("#api-tokens .member-row button", "Revoke");
  await answerConfirm("Revoke token");
  await page.waitForSelector("#api-tokens .member-row", { hidden: true });
  if ((await apiStatus(apiToken)) !== 401) problems.push("revoked API token still works");

  step("bot icon: upload one in the Applications settings; the bot's comment shows the owner's avatar with the bot's icon on the card");
  // The password window of the token steps may be over by now.
  await apiSend("POST", "/me/sudo", { password: "correct horse battery" });
  await openSettingsPage("/settings/applications");
  await typeInto('.bots input[aria-label="Bot name"]', "E2E Triage");
  await page.click(".bots form .button");
  await page.waitForSelector(".bots .user-row");
  if (await page.$(".bots .user-row .avatar img")) problems.push("bot icon: a bot without an upload shows a picture");
  if (!(await page.$(".bots .user-row .avatar .avatar-robot"))) problems.push("bot icon: a bot without an upload does not show the default robot");
  await (await page.$('input[aria-label="Icon picture of E2E Triage"]')).uploadFile(photoPath);
  await page.waitForFunction(() => {
    const img = document.querySelector(".bots .user-row .avatar img");
    return img?.complete && img.naturalWidth > 0;
  });
  await shot("05-bot-icon-settings");
  const botBoardPath = savedBoardPath.slice("/api".length);
  const bot = (await api("/bots")).find((candidate) => candidate.name === "E2E Triage");
  const botToken = (await apiSend("POST", `/bots/${bot.id}/tokens`, { name: "e2e" })).token;
  await apiSend("POST", `${botBoardPath}/members`, { user_id: bot.id, role: "editor" });
  const botCardId = (await api(botBoardPath)).cards[0].id;
  const botComment = await fetch(`${baseUrl}/api/cards/${botCardId}/comments`, {
    method: "POST",
    headers: { Authorization: `Bearer ${botToken}`, "Content-Type": "application/json" },
    body: JSON.stringify({ body: "Triaged by the bot" }),
  });
  if (botComment.status !== 201) problems.push(`bot icon: the bot's comment answered ${botComment.status}`);
  const ownerName = (await api("/me")).name;
  await page.goto(`${savedBoardUrl}/c/${botCardId}`);
  await page.waitForSelector(".card-dialog .comment .avatar-bot");
  const botAvatarLabel = await page.$eval(".card-dialog .comment .avatar-bot", (el) => el.getAttribute("aria-label"));
  if (botAvatarLabel !== `E2E Triage (bot of ${ownerName})`) problems.push(`bot icon: the comment's avatar is labelled "${botAvatarLabel}"`);
  const isBotIconLoaded = await page
    .waitForFunction(() => {
      const img = document.querySelector(".card-dialog .comment .avatar-bot-badge img");
      return img?.complete && img.naturalWidth > 0;
    }, { timeout: 5000 })
    .then(() => true, () => false);
  if (!isBotIconLoaded) problems.push("bot icon: the badge of the comment's avatar does not show the uploaded icon");
  await shot("05-bot-avatar-card-activity");
  await page.keyboard.press("Escape");

  step("settings pages: the sidebar leads to every page and marks the current one, back and forward work, it is a menu on a phone");
  const platformId = (await api("/teams")).find((team) => team.name === "Platform").id;
  const isAdmin = (await api("/me")).is_admin;
  const currentLink = () => page.$eval('.settings-nav [aria-current="page"]', (link) => link.getAttribute("href")).catch(() => null);
  const headingIs = async (text) => page.waitForFunction((text) => document.querySelector(".settings-page h1")?.textContent === text, { timeout: 5000 }, text).then(() => true, () => false);
  await openSettingsPage("/settings/profile");
  if (!(await page.$('nav[aria-label="Settings"]'))) problems.push("settings: the sidebar is not a labelled nav landmark");
  const pages = [
    ["/settings/activity", "Activity"],
    ["/settings/notifications", "Notifications"],
    ["/settings/preferences", "Settings"],
    ["/settings/applications", "Applications"],
    [`/settings/teams/${platformId}/boards`, "Platform"],
    [`/settings/teams/${platformId}/members`, "Platform"],
    [`/settings/teams/${platformId}/settings`, "Platform"],
  ];
  for (const [path, heading] of pages) {
    await goToSettingsPage(path);
    if (!(await headingIs(heading)) || (await currentLink()) !== path || new URL(page.url()).pathname !== path) problems.push(`settings: ${path} did not open as the current page (${await currentLink()})`);
  }
  if (isAdmin !== Boolean(await page.$('.settings-nav a[href="/admin"]'))) problems.push("settings: the server settings link is not shown to exactly the instance admins");
  await page.goBack();
  if ((await currentLink()) !== `/settings/teams/${platformId}/members`) problems.push("settings: Back did not return to the previous page");
  await page.goForward();
  if ((await currentLink()) !== `/settings/teams/${platformId}/settings`) problems.push("settings: Forward did not return to the next page");
  // The close button leads back to the page the settings were opened from, past every settings page.
  await page.goto(`${baseUrl}/b/${boardId}`);
  await page.waitForSelector(".card-front");
  await openSettingsPage("/settings/profile");
  await goToSettingsPage("/settings/preferences");
  await page.click(".settings-close");
  await page.waitForSelector(".card-front");
  if (new URL(page.url()).pathname !== `/b/${boardId}`) problems.push(`settings: the close button did not return to the board (${new URL(page.url()).pathname})`);
  await page.goto(`${baseUrl}/settings/activity`);
  await page.waitForSelector(".settings-page .archive-item");
  await page.goto(`${baseUrl}/t/${platformId}`);
  await page.waitForSelector(".settings-page .tile-create");
  if (new URL(page.url()).pathname !== `/settings/teams/${platformId}/boards`) problems.push("settings: the old team address did not lead to the team's boards");
  await shot("06e-settings-light");
  await page.setViewport({ width: 390, height: 780, isMobile: true, hasTouch: true });
  await page.waitForSelector(".settings-menu-toggle");
  if (await page.$eval(".settings-nav", (nav) => getComputedStyle(nav).display !== "none")) problems.push("settings: the sidebar is open on a phone before the menu is opened");
  await goToSettingsPage("/settings/activity");
  if (await page.$eval(".settings-nav", (nav) => getComputedStyle(nav).display !== "none")) problems.push("settings: the menu stays open after a page is picked");
  if ((await currentLink()) !== "/settings/activity") problems.push("settings: the phone menu did not open the page");
  await shot("06e-settings-phone");
  await page.setViewport({ width: 1280, height: 800 });
  await page.waitForSelector(".settings-nav");

  step("dark theme");
  await page.waitForSelector(".topbar .avatar-button");
  await openSettingsPage("/settings/preferences");
  await clickText(".settings-page .segmented button", "Dark");
  await sleep(300);
  await shot("06-profile-dark");
  await page.goBack();
  await shot("06b-home-dark");
  step("account import in dark and on a phone");
  await trelloAccountScreens("dark", { width: 1280, height: 1500 });
  await trelloAccountScreens("phone", { width: 390, height: 2000, isMobile: true, hasTouch: true });

  await page.goto(`${baseUrl}/b/${boardId}`);
  await page.waitForSelector(".card-front");
  await page.click(".card-front");
  await page.waitForSelector(".card-dialog");
  await shot("07-card-dark");
  await page.keyboard.press("Escape");
  await shot("08-board-dark");
  await openChat(page);
  await shot("08a-chat-dark");
  await page.keyboard.press("f");
  await page.waitForSelector(".filter-panel");
  await sleep(200);
  await page.keyboard.type("ship");
  await sleep(300);
  await shot("08b-filter-dark");
  await page.keyboard.press("Escape");
  await clickText(".filter-status button", "Clear");
  await sleep(300);
  await (await cardFrontWithTitle("Ship it")).click();
  await page.waitForSelector(".card-links");
  await shot("08c-card-links-dark");
  await page.keyboard.press("Escape");

  step("import a Trello board");
  await openTrelloImport();
  await mapFirstTrelloMemberToErin();
  await shot("08c-import-trello-mapped-dark");
  await clickText(".import-target button", "Import board");
  // The export has notes (unsupported attachments), so the page lists them before the board opens.
  await page.waitForSelector(".import-page .import-warnings");
  await clickText(".import-page a", "Website Relaunch");
  await page.waitForSelector(".board-page .list");
  await sleep(500);
  const importedLists = await page.$$eval(".list", (lists) => lists.map((list) => list.getAttribute("aria-label")));
  if (importedLists.join() !== "Backlog,Doing,Done") problems.push(`imported lists: ${importedLists}`);
  const importedTitles = await page.$$eval(".card-title", (titles) => titles.map((title) => title.textContent));
  if (!importedTitles.includes("Write launch plan") || importedTitles.length !== 3) problems.push(`imported cards: ${importedTitles}`);
  const importedLabels = await page.$$eval(".label-chip", (chips) => chips.length);
  if (importedLabels < 3) problems.push(`imported labels on cards: ${importedLabels}`);
  await shot("08d-imported-board-dark");
  await clickText(".card-front", "Write launch plan");
  await page.waitForSelector(".card-dialog .comment");
  const importedChecklists = await page.$$eval(".checklist", (lists) => lists.length);
  const importedComments = await page.$$eval(".comment", (comments) => comments.map((comment) => comment.textContent));
  if (importedChecklists !== 2) problems.push(`imported checklists: ${importedChecklists}`);
  if (importedComments.length !== 2 || !importedComments.some((text) => text.includes("Originally by Carol Unmapped"))) problems.push(`imported comments: ${importedComments}`);
  await shot("08e-imported-card-dark");
  await page.keyboard.press("Escape");
  await page.waitForSelector(".card-dialog", { hidden: true });

  step("phone width");
  await page.setViewport({ width: 390, height: 780, isMobile: true, hasTouch: true });
  await shot("09-chat-phone");
  await closeChat(page);
  await shot("09-board-phone");
  await page.click(".card-front");
  await page.waitForSelector(".card-dialog");
  await shot("10-card-phone");
  await page.keyboard.press("Escape");
  step("link previews on a phone and in dark");
  await showLinkPreviews("phone");
  await page.setViewport({ width: 1280, height: 800 });
  await showLinkPreviews("dark");
  await page.setViewport({ width: 390, height: 780, isMobile: true, hasTouch: true });
  previewSite.close();
  await page.goto(`${baseUrl}/admin`);
  await page.waitForSelector(".overview-list");
  await goToSettingsPage("/admin/general");
  await page.waitForSelector(".mode-option");
  await goToSettingsPage("/admin/users");
  await page.waitForSelector(".user-row");
  await shot("11-admin-users-phone");
  await goToSettingsPage("/admin/boards");
  await page.waitForSelector(".admin-boards tbody tr");
  await filterBoardsByUser("Ines", "11c-admin-boards-picker-phone");
  await shot("11b-admin-boards-phone");
  await page.setViewport({ width: 1280, height: 800 });

  step("server settings in dark");
  await page.goto(`${baseUrl}/admin`);
  await page.waitForSelector(".overview-list");
  await goToSettingsPage("/admin/general");
  await page.waitForSelector(".mode-option");
  await shot("08c-admin-general-dark");
  await page.setViewport({ width: 1280, height: 1400 });
  await page.screenshot({ path: `${shotsDir}/08c-admin-general-build-dark.png` });
  await page.setViewport({ width: 1280, height: 800 });
  await goToSettingsPage("/admin/users");
  await page.waitForSelector(".user-row");
  await shot("08d-admin-users-dark");
  await goToSettingsPage("/admin/boards");
  await page.waitForSelector(".admin-boards tbody tr");
  await filterBoardsByUser("Ines", "08h-admin-boards-picker-dark");
  await shot("08g-admin-boards-dark");
  await goToSettingsPage("/admin/users");
  await page.waitForSelector(".member-row");
  await shot("08e-admin-invites-dark");
  await goToSettingsPage("/admin/link-types");
  await page.waitForSelector(".link-type-row");
  await shot("08f-admin-link-types-dark");

  step("reconnect: the page that failed to load reads again, a login that cannot be asked is not a logout, an ended session leads to the login page");
  await page.evaluate(() => localStorage.setItem("lanes-offline-saving", "off"));
  await page.goto(`${baseUrl}/settings/profile`);
  await page.waitForSelector(".settings-page");
  // A page opened while the server cannot be reached shows an error, and shows the boards once it can again.
  const goHomeInTheApp = () =>
    page.evaluate(() => {
      history.pushState({}, "", "/");
      dispatchEvent(new PopStateEvent("popstate"));
    });
  await setOffline(true);
  await goHomeInTheApp();
  await page.waitForSelector(".page-message.form-error");
  await page.waitForSelector("html[data-offline]", { timeout: 10000 });
  await setOffline(false);
  await page.waitForSelector(".home-section", { timeout: 20000 });

  // A page started while the server cannot be reached does not know the login: it neither shows the login page nor loads forever.
  await setOffline(true);
  await page.reload();
  await page.waitForFunction(() => document.querySelector(".page-message")?.textContent.includes("can't be reached"), { timeout: 10000 });
  await page.waitForSelector("html[data-offline]", { timeout: 10000 });
  await setOffline(false);
  await page.waitForSelector(".home-section", { timeout: 20000 });
  if (new URL(page.url()).pathname !== "/") problems.push(`reconnect: the page moved to ${page.url()}`);

  // A /me that answers a JSON 500 is neither a logout nor a dead end: the page asks again by itself.
  // The page's own fetch is wrapped: the service worker's requests are out of reach of request interception.
  await page.evaluateOnNewDocument(() => {
    const realFetch = window.fetch;
    window.fetch = (input, init) =>
      localStorage.getItem("e2e-me-broken") && new URL(new Request(input).url).pathname === "/api/me"
        ? Promise.resolve(new Response('{"error":"internal error"}', { status: 500, headers: { "Content-Type": "application/json" } }))
        : realFetch(input, init);
  });
  await page.evaluate(() => localStorage.setItem("e2e-me-broken", "1"));
  await page.reload();
  await page.waitForFunction(() => document.querySelector(".page-message")?.textContent.includes("can't be reached"), { timeout: 10000 });
  await page.evaluate(() => localStorage.removeItem("e2e-me-broken"));
  await page.waitForSelector(".home-section", { timeout: 20000 });

  // The session ended while the connection was down: the login page, and back to where the user was afterwards.
  await page.goto(`${baseUrl}/settings/profile`);
  await page.waitForSelector(".settings-page");
  await setOffline(true);
  await goHomeInTheApp();
  await page.waitForSelector(".page-message.form-error");
  await page.waitForSelector("html[data-offline]", { timeout: 10000 });
  await page.deleteCookie(...(await page.cookies()));
  await setOffline(false);
  await page.waitForSelector('input[type="email"]', { timeout: 20000 });
  await typeInto('input[type="email"]', email);
  await typeInto('input[type="password"]', "correct horse battery");
  await page.click("button.primary");
  await page.waitForSelector(".home-section", { timeout: 10000 });
  if (new URL(page.url()).pathname !== "/") problems.push(`reconnect: after the login the user is at ${page.url()}, not where they were`);

  // The same after a reload: the page that could not ask /me must show the login page, not the outage message, once the session turns out to be gone.
  const logInAgain = async () => {
    await page.waitForSelector('input[type="email"]', { timeout: 20000 });
    await typeInto('input[type="email"]', email);
    await typeInto('input[type="password"]', "correct horse battery");
    await page.click("button.primary");
  };
  await page.goto(`${baseUrl}/settings/profile`);
  await page.waitForSelector(".settings-page");
  await setOffline(true);
  await page.reload();
  await page.waitForFunction(() => document.querySelector(".page-message")?.textContent.includes("can't be reached"), { timeout: 10000 });
  await page.waitForSelector("html[data-offline]", { timeout: 10000 });
  await page.deleteCookie(...(await page.cookies()));
  await setOffline(false);
  await logInAgain();
  await page.waitForSelector(".settings-page", { timeout: 10000 });

  // A /me answer that is still on its way when the user logs out must not bring the user back.
  await page.goto(`${baseUrl}/settings/profile`);
  await page.waitForSelector(".settings-page");
  await page.evaluate(() => {
    const realFetch = window.fetch;
    window.fetch = (input, init) => {
      const answer = realFetch(input, init);
      if (new URL(typeof input === "string" ? input : input.url, location.href).pathname !== "/api/me" || !window.holdMe) return answer;
      window.meIsHeld = true;
      return new Promise((resolve) => (window.releaseMe = () => answer.then(resolve)));
    };
  });
  await setOffline(true);
  await goHomeInTheApp();
  await page.waitForSelector(".page-message.form-error");
  await page.waitForSelector("html[data-offline]", { timeout: 10000 });
  await page.evaluate(() => (window.holdMe = true));
  await setOffline(false);
  await page.waitForFunction(() => window.meIsHeld, { timeout: 20000 });
  await page.click(".topbar .avatar-button");
  await clickText(".popover .menu-item", "Log out");
  await page.waitForSelector('input[type="email"]');
  await page.evaluate(() => {
    window.holdMe = false;
    window.releaseMe();
  });
  await sleep(500);
  if (!(await page.$('input[type="email"]'))) problems.push("reconnect: a /me answer that came after the logout brought the user back");
  await logInAgain();
  await page.waitForSelector(".home-section", { timeout: 10000 });

  // A read that keeps failing while the server is reachable (the app's own 503, an error page of the web server) is shown as an error and not read in a loop.
  for (const [kind, answer] of [
    ["the app's 503", { body: '{"error":"busy"}', status: 503, type: "application/json" }],
    ["an error page of the web server", { body: "<html>502 Bad Gateway</html>", status: 502, type: "text/html" }],
  ]) {
    await page.goto(`${baseUrl}/settings/profile`);
    await page.waitForSelector(".settings-page");
    await page.evaluate((answer) => {
      const realFetch = window.fetch;
      window.boardReads = 0;
      window.fetch = (input, init) => {
        if (new URL(typeof input === "string" ? input : input.url, location.href).pathname !== "/api/boards") return realFetch(input, init);
        window.boardReads++;
        return Promise.resolve(new Response(answer.body, { status: answer.status, headers: { "Content-Type": answer.type } }));
      };
    }, answer);
    await goHomeInTheApp();
    await page.waitForSelector(".page-message.form-error");
    await sleep(5000);
    const reads = await page.evaluate(() => window.boardReads);
    if (reads !== 1) problems.push(`reconnect: ${kind} made the page read the boards ${reads} times, not once`);
  }
  // A 401 whose check of /me meets the web server's error page leaves the login unknown: the user stays.
  await page.goto(`${baseUrl}/settings/profile`);
  await page.waitForSelector(".settings-page");
  await page.evaluate(() => {
    const realFetch = window.fetch;
    window.fetch = (input, init) => {
      const path = new URL(typeof input === "string" ? input : input.url, location.href).pathname;
      if (path === "/api/boards") return Promise.resolve(new Response('{"error":"unauthorized"}', { status: 401, headers: { "Content-Type": "application/json" } }));
      if (path === "/api/me") return Promise.resolve(new Response("<html>502 Bad Gateway</html>", { status: 502, headers: { "Content-Type": "text/html" } }));
      return realFetch(input, init);
    };
  });
  await goHomeInTheApp();
  await page.waitForSelector(".page-message.form-error");
  if (!(await page.$(".topbar .avatar-button"))) problems.push("reconnect: a 401 followed by an error page of the web server logged the user out");
  await page.goto(`${baseUrl}/`);
  await page.waitForSelector(".home-section");

  step("logout, even offline, clears what the device saved: nothing of the board is left");
  await page.evaluate(() => localStorage.setItem("lanes-offline-saving", "on"));
  await page.goto(savedBoardUrl);
  await page.waitForSelector(".card-front");
  await sleep(500);
  await page.reload();
  await page.waitForSelector(".card-front");
  await waitForSavedData(true, savedBoardPath);
  await setOffline(true);
  await page.reload();
  await page.waitForSelector(".card-front");
  const otherTab = await browser.newPage();
  await otherTab.goto(savedBoardUrl);
  await otherTab.waitForSelector(".card-front");
  await page.bringToFront();
  await page.click(".topbar .avatar-button");
  await clickText(".popover .menu-item", "Log out");
  const showsLogIn = () => [...document.querySelectorAll(".topbar a")].some((link) => link.textContent === "Log in");
  await page.waitForFunction(showsLogIn);
  await otherTab.waitForFunction(showsLogIn, { timeout: 10000 });
  await otherTab.close();
  await waitForSavedData(false, null);
  // While the logout is pending the worker answers the API itself, even to a request that bypasses the app.
  // The answer must be the worker's own ("Logging out", the server never says that), whatever way /api is spelled.
  for (const path of ["/api/me", "/%61pi/me", "/api//me", "/api/%2e/me"]) {
    const answer = await page.evaluate((path) => fetch(path).then(async (response) => ({ status: response.status, error: (await response.json().catch(() => ({}))).error })), path);
    if (answer.status !== 401 || answer.error !== "Logging out") problems.push(`a pending logout: ${path} answered ${JSON.stringify(answer)}, not the worker's 401`);
  }
  await page.goto(savedBoardUrl);
  await page.waitForFunction(() => document.querySelector("#root")?.textContent.length > 0);
  if (await page.$(".card-front")) problems.push("logged out and offline, the board is still readable");
  await setOffline(false);
  // The logout that could not be sent offline ends the server session as soon as the connection is back.
  await page.waitForFunction(() => localStorage.getItem("lanes-pending-logout") === null, { timeout: 20000 });
  const statusAfterReconnect = await page.evaluate(() => fetch("/api/me").then((response) => response.status));
  if (statusAfterReconnect !== 401) problems.push(`after a logout offline and the reconnect, /api/me answers ${statusAfterReconnect}, not 401`);
} catch (error) {
  problems.push(`script: ${error.stack}`);
  await shot("99-failure").catch(() => {});
}

await browser.close();
if (problems.length) {
  console.log(`\n${problems.length} problem(s):\n${problems.join("\n")}`);
  process.exit(1);
}
console.log("\nno problems");
