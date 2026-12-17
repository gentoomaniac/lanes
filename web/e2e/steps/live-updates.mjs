// Steps of the live stream: changes reaching a second user, many tabs, the back/forward cache.
import { TimeoutError } from "puppeteer-core";
import { baseUrl } from "../lib.mjs";
import { defineStep } from "../runner.mjs";

export const liveUpdates = defineStep("live-updates", "live updates: changes of the first user reach the second without a reload", ["second-user"], async (ctx) => {
  const { api, apiSend, boardId, otherPage, problems } = ctx;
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
  Object.assign(ctx, { cardInList, lists });
});

export const liveStreamRetry = defineStep("live-stream-retry", "live updates: a stream the server refused once (a restart answers 502) comes back with the board", ["live-updates"], async (ctx) => {
  const { apiSend, boardId, cardInList, lists, otherPage, problems } = ctx;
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
});

export const liveOverviewBoards = defineStep("live-overview-boards", "live overview: the home page of the second user gains, renames and loses a board without a reload", ["live-updates"], async (ctx) => {
  const { apiSend, otherPage, problems } = ctx;
  const olive = await apiSend("GET", "/me", undefined, otherPage);
  await otherPage.goto(`${baseUrl}/`);
  await otherPage.waitForSelector(".tile");
  // The page is not reloaded: this marker would be gone.
  await otherPage.evaluate(() => {
    window.lanesNotReloaded = true;
  });
  const tileShown = (title, isShown) => [...document.querySelectorAll(".tile-title")].some((tile) => tile.textContent.includes(title)) === isShown;
  const expectTile = async (title, isShown, what) => {
    try {
      await otherPage.waitForFunction(tileShown, { timeout: 10000 }, title, isShown);
    } catch (error) {
      problems.push(`live overview: the home page did not ${what} (${error.message})`);
    }
  };

  const board = await apiSend("POST", "/boards", { title: "Tile alpha" });
  await apiSend("POST", `/boards/${board.id}/members`, { user_id: olive.id, role: "viewer" });
  await expectTile("Tile alpha", true, "gain the board");
  await apiSend("PATCH", `/boards/${board.id}`, { title: "Tile omega" });
  await expectTile("Tile omega", true, "show the rename");
  await apiSend("DELETE", `/boards/${board.id}/members/${olive.id}`);
  await expectTile("Tile omega", false, "lose the board");
  if (!(await otherPage.evaluate(() => window.lanesNotReloaded))) problems.push("live overview: the home page was reloaded instead of updating itself");

  await apiSend("PATCH", `/boards/${board.id}`, { archived: true });
  await apiSend("DELETE", `/boards/${board.id}`);
  // Later steps expect the second user on the board.
  await otherPage.goto(`${baseUrl}/b/${ctx.boardId}`);
  await otherPage.waitForSelector(".card-front");
});

export const liveOverviewCards = defineStep("live-overview-cards", "live overview: the cards page of the second user shows a new card and its move without a reload", ["live-updates"], async (ctx) => {
  const { apiSend, lists, otherPage, problems } = ctx;
  await otherPage.goto(`${baseUrl}/cards`);
  await otherPage.waitForSelector(".cards-page .workspace-table");
  await otherPage.evaluate(() => {
    window.lanesNotReloaded = true;
  });
  const rowShows = (title, listTitle) => [...document.querySelectorAll(".workspace-row")].some((row) => row.textContent.includes(title) && row.textContent.includes(listTitle));
  const expectRow = async (listTitle, what) => {
    try {
      await otherPage.waitForFunction(rowShows, { timeout: 10000 }, "Overview card", listTitle);
    } catch (error) {
      problems.push(`live overview: the cards page did not ${what} (${error.message})`);
    }
  };

  const card = await apiSend("POST", `/lists/${lists[0].id}/cards`, { title: "Overview card" });
  await apiSend("PATCH", `/cards/${card.id}`, { due_at: new Date(Date.now() + 3 * 24 * 3600 * 1000).toISOString() });
  await expectRow(lists[0].title, "show the new card");
  await apiSend("POST", `/cards/${card.id}/move`, { list_id: lists[1].id, index: 0 });
  await expectRow(lists[1].title, "show the card in its new list");
  if (!(await otherPage.evaluate(() => window.lanesNotReloaded))) problems.push("live overview: the cards page was reloaded instead of updating itself");

  await apiSend("PATCH", `/cards/${card.id}`, { archived: true });
  await apiSend("DELETE", `/cards/${card.id}`);
  // Later steps expect the second user on the board.
  await otherPage.goto(`${baseUrl}/b/${ctx.boardId}`);
  await otherPage.waitForSelector(".card-front");
});

// Browsers allow six HTTP/1.1 connections per host. Each tab holds one live stream, so five
  // tabs leave one connection for everything else.
export const fiveTabs = defineStep("five-tabs", "five tabs in one browser: requests still get through", ["chat-hidden-card"], async (ctx) => {
  const { boardId, browser, clickText, page, problems, secret } = ctx;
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
  Object.assign(ctx, { tabs });
});

export const backForwardCache = defineStep("back-forward-cache", "back/forward cache: a restored board still gets live updates", ["five-tabs", "live-updates"], async (ctx) => {
  const { api, apiSend, boardId, cardInList, page, problems, tabs } = ctx;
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
});
