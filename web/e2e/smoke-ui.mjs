// Helpers of the smoke test that know the screens of the app (the settings pages, confirm dialogs, drag and
// drop) or the connection of the browser.
import { fileURLToPath } from "node:url";
import { TimeoutError } from "puppeteer-core";
import { baseUrl, sleep, watchPage } from "./lib.mjs";
import { FAKE_TRELLO_BOARDS, fakeImportView } from "./fixtures.mjs";

const fixture = fileURLToPath(new URL("../../testdata/trello/board.json", import.meta.url));

export function createUiHelpers({ browser, clickText, clickWhenStable, expectErrors, page, problems, settle, shot, shotsDir, waitForApi }) {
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
      // The settings can open between the check and the click, which takes the button away; the click gives up after the time the settings need to show, not after the default 30 s.
      if (!(await page.$(".settings-page"))) {
        await clickWhenStable('[aria-label="Board menu"]', { timeout: 5000 }).catch((error) => {
          if (!(error instanceof TimeoutError)) throw error;
        });
      }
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

  /** Real mouse drag in small steps; @hello-pangea/dnd needs movement to start a drag. */
  async function drag(from, to) {
    const source = await from.boundingBox();
    const target = await to.boundingBox();
    await page.mouse.move(source.x + source.width / 2, source.y + source.height / 2);
    await page.mouse.down();
    await page.mouse.move(source.x + source.width / 2 + 5, source.y + source.height / 2 + 5, { steps: 3 });
    await page.mouse.move(target.x + target.width / 2, target.y + target.height / 2, { steps: 15 });
    // Kept: the library settles on the drop target over a few animation frames after the last move, and shows nothing that says when.
    await sleep(300);
    const moved = waitForApi("POST", "/cards/");
    await page.mouse.up();
    await moved;
    await settle();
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

  /**
   * Walks through the account import on a second page with the Trello endpoints mocked: the real
   * ones need the real Trello. Takes screenshots named after the label (light, dark or phone).
   */
  async function trelloAccountScreens(label, viewport) {
    const mock = { account: { api_key: "", connected: false }, latest: null };
    const trelloPage = await browser.newPage();
    watchPage(trelloPage, problems, { label: `trello ${label}` });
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

  let stopExpectingCutFailures = null;

  /**
   * Cuts or restores the connection of the page and of its service worker; puppeteer's
   * setOfflineMode only reaches the page, and the worker would still fetch from the network.
   * The requests that fail while it is cut are expected.
   */
  async function setOffline(isOffline) {
    if (isOffline && !stopExpectingCutFailures) stopExpectingCutFailures = expectErrors(/ERR_INTERNET_DISCONNECTED|ERR_FAILED/);
    await page.setOfflineMode(isOffline);
    // The worker's emulation lasts as long as the session is attached.
    await workerSession?.detach().catch(() => {});
    workerSession = null;
    if (!isOffline) {
      stopExpectingCutFailures?.();
      stopExpectingCutFailures = null;
      return;
    }
    const workerTarget = browser.targets().find((target) => target.type() === "service_worker");
    workerSession = await workerTarget.createCDPSession();
    await workerSession.send("Network.enable");
    await workerSession.send("Network.emulateNetworkConditions", { offline: true, latency: 0, downloadThroughput: -1, uploadThroughput: -1 });
  }

  return { switchViewport, openBoardSettings, goToBoardSettingsPage, closeBoardSettings, goToSettingsPage, openSettingsPage, answerConfirm, drag, filterBoardsByUser, openTrelloImport, mapFirstTrelloMemberToErin, trelloAccountScreens, waitForSavedData, setOffline };
}
