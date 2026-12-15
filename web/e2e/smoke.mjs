// Browser smoke test: walks through the main flows against a running Lanes (BASE_URL), reports
// console errors and saves screenshots to SHOTS_DIR. Run it with `make e2e`.
import { mkdirSync } from "node:fs";
import puppeteer from "puppeteer-core";

const baseUrl = process.env.BASE_URL ?? "http://127.0.0.1:15173";
const shotsDir = process.env.SHOTS_DIR ?? `${process.env.HOME}/.cache/trello-work/e2e-shots`;
const chrome = process.env.CHROME ?? "/usr/bin/google-chrome-stable";
mkdirSync(shotsDir, { recursive: true });

const problems = [];
const unique = Date.now().toString(36);
const email = `e2e-${unique}@example.com`;

const browser = await puppeteer.launch({ executablePath: chrome, headless: true, args: ["--no-sandbox"] });
const page = await browser.newPage();
await page.setViewport({ width: 1280, height: 800 });
page.on("console", (message) => {
  // The 401 of GET /api/me for logged-out visitors is expected.
  if (message.type() === "error" && !message.text().includes("401")) problems.push(`console: ${message.text()}`);
});
page.on("pageerror", (error) => problems.push(`pageerror: ${error.message}`));
page.on("dialog", (dialog) => void dialog.accept());

const step = (name) => console.log(`- ${name}`);
const shot = (name) => page.screenshot({ path: `${shotsDir}/${name}.png` });
const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));

/** Clicks the first element of the selector whose text contains the given text. */
async function clickText(selector, text) {
  const handle = await page.evaluateHandle(
    (selector, text) => [...document.querySelectorAll(selector)].find((el) => el.textContent.includes(text)),
    selector,
    text,
  );
  const element = handle.asElement();
  if (!element) throw new Error(`no ${selector} with text "${text}"`);
  await element.click();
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

async function api(path) {
  return page.evaluate(async (path) => (await fetch(`/api${path}`)).json(), path);
}

async function apiSend(method, path, body) {
  return page.evaluate(
    async (method, path, body) => {
      const response = await fetch(`/api${path}`, {
        method,
        headers: { "X-Requested-With": "lanes", "Content-Type": "application/json" },
        body: JSON.stringify(body),
      });
      return response.json();
    },
    method,
    path,
    body,
  );
}

try {
  step("register");
  await page.goto(`${baseUrl}/register`);
  await typeInto('input[autocomplete="name"]', "Erin E2E");
  await typeInto('input[type="email"]', email);
  await typeInto('input[type="password"]', "correct horse battery");
  await shot("00-register");
  await page.click("button.primary");
  await page.waitForSelector(".topbar .avatar");

  step("create team");
  await clickText(".topbar button", "Create");
  await clickText(".popover .menu-item", "Create team");
  await typeInto('.dialog input', "Platform");
  await page.click(".dialog button.primary");
  await page.waitForSelector(".member-row");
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
  await clickText(".card-dialog button", "Save");
  await sleep(300);
  await clickText(".sidebar-button", "Labels");
  await page.click(".popover .label-row:nth-child(1) input");
  await page.click(".popover .label-row:nth-child(4) input");
  await page.keyboard.press("Escape");
  await clickText(".sidebar-button", "Members");
  await page.click(".popover .picker-row input");
  await page.keyboard.press("Escape");
  await clickText(".sidebar-button", "Dates");
  await page.$eval('.popover label:nth-child(2) input', (input) => {
    const setter = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value").set;
    setter.call(input, new Date(Date.now() + 3600_000 * 5).toISOString().slice(0, 16));
    input.dispatchEvent(new Event("input", { bubbles: true }));
  });
  await sleep(400);
  await page.keyboard.press("Escape");
  await clickText(".sidebar-button", "Cover");
  await page.click('.popover [aria-label="Cover blue"]');
  await sleep(300);

  step("checklist and comment");
  await clickText(".sidebar-button", "Checklist");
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
  await clickText(".card-dialog button.primary", "Save");
  await page.waitForSelector(".comment");
  await sleep(300);
  await shot("04-card-light");

  step("close the dialog and check the card front");
  await page.keyboard.press("Escape");
  await page.waitForSelector(".card-dialog", { hidden: true });
  const front = await page.$eval(".card-front", (el) => el.textContent);
  if (!front.includes("1/2")) problems.push(`card front misses the checklist badge: "${front}"`);
  await shot("05-board-with-badges");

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

  step("board settings: background, archive and restore");
  const boardId = page.url().split("/b/")[1].split("/")[0];
  await page.click('[aria-label="Board menu"]');
  await page.waitForSelector(".settings-dialog");
  await page.click('.settings-dialog [aria-label="Background gradient ocean"]');
  await sleep(300);
  await shot("05b-settings");
  await page.keyboard.press("Escape");
  await page.click(".list-slot:nth-child(3) .icon-button");
  await clickText(".popover .menu-item", "Archive this list");
  await sleep(500);
  if ((await page.$$(".list")).length !== 2) problems.push("archiving the third list did not remove it");
  await page.click('[aria-label="Board menu"]');
  await page.waitForSelector(".archived-row");
  await shot("05c-archived");
  await clickText(".archived-row button", "Restore");
  await sleep(500);
  await page.keyboard.press("Escape");
  if ((await page.$$(".list")).length !== 3) problems.push("restoring the list did not bring it back");

  step("delete an archived list for good");
  await page.click(".list-slot:nth-child(3) .icon-button");
  await clickText(".popover .menu-item", "Archive this list");
  await sleep(500);
  await page.click('[aria-label="Board menu"]');
  await page.waitForSelector(".archived-row");
  await clickText(".archived-row button", "Delete");
  await sleep(500);
  if (await page.$(".archived-row")) problems.push("deleting the archived list left it in the archived items");
  await page.keyboard.press("Escape");
  const listsAfterDelete = (await api(`/boards/${page.url().split("/b/")[1].split("/")[0]}`)).lists;
  if (listsAfterDelete.length !== 2) problems.push("deleted list is still on the board");

  step("second user: add as observer, check read-only view");
  const other = await browser.createBrowserContext();
  const otherPage = await other.newPage();
  await otherPage.setViewport({ width: 1280, height: 800 });
  otherPage.on("pageerror", (error) => problems.push(`other pageerror: ${error.message}`));
  await otherPage.goto(`${baseUrl}/register`);
  await otherPage.type('input[autocomplete="name"]', "Olive Observer");
  await otherPage.type('input[type="email"]', `obs-${unique}@example.com`);
  await otherPage.type('input[type="password"]', "correct horse battery");
  await otherPage.click("button.primary");
  await otherPage.waitForSelector(".topbar .avatar");
  await page.click('[aria-label="Board menu"]');
  await page.waitForSelector(".settings-dialog");
  await page.type('.settings-dialog input[aria-label="Search people"]', `obs-${unique}`);
  await page.waitForSelector(".user-results .menu-item");
  await page.click(".user-results .menu-item");
  await sleep(600);
  await page.select('.settings-dialog select[aria-label="Role of Olive Observer"]', "observer");
  await sleep(600);
  await page.keyboard.press("Escape");
  await otherPage.goto(`${baseUrl}/b/${boardId}`);
  await otherPage.waitForSelector(".board-page");
  await sleep(400);
  if ((await otherPage.$$(".composer-open")).length) problems.push("observer sees composers");
  await otherPage.screenshot({ path: `${shotsDir}/05d-observer.png` });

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
  await other.close();

  step("public board while logged out");
  await page.click(".board-header .board-button:not(.icon)");
  await clickText(".popover .menu-item", "Public");
  await sleep(500);
  const anonymous = await browser.createBrowserContext();
  const anonymousPage = await anonymous.newPage();
  await anonymousPage.setViewport({ width: 1280, height: 800 });
  await anonymousPage.goto(`${baseUrl}/b/${boardId}`);
  await anonymousPage.waitForSelector(".board-page");
  await sleep(400);
  const loginLink = await anonymousPage.$(".topbar a.button");
  if (!loginLink) problems.push("logged-out visitor does not get a Log in button");
  if ((await anonymousPage.$$(".composer-open")).length) problems.push("logged-out visitor sees composers");
  await anonymousPage.screenshot({ path: `${shotsDir}/05e-public.png` });
  await anonymous.close();

  step("home page");
  await page.goto(`${baseUrl}/`);
  await page.waitForSelector(".tile");
  await shot("05f-home-light");

  step("phone width, light");
  await page.setViewport({ width: 390, height: 780, isMobile: true, hasTouch: true });
  await page.goto(`${baseUrl}/b/${boardId}`);
  await page.waitForSelector(".card-front");
  await shot("08z-board-phone-light");
  await page.click(".card-front");
  await page.waitForSelector(".card-dialog");
  await shot("08z2-card-phone-light");
  await page.keyboard.press("Escape");
  await page.setViewport({ width: 1280, height: 800 });

  step("dark theme");
  await page.click(".topbar .avatar-button");
  await clickText(".popover .menu-item", "Profile");
  await clickText(".dialog .segmented button", "Dark");
  await sleep(300);
  await shot("06-profile-dark");
  await page.keyboard.press("Escape");
  await shot("06b-home-dark");
  await page.goto(`${baseUrl}/b/${boardId}`);
  await page.waitForSelector(".card-front");
  await page.click(".card-front");
  await page.waitForSelector(".card-dialog");
  await shot("07-card-dark");
  await page.keyboard.press("Escape");
  await shot("08-board-dark");
  await page.keyboard.press("f");
  await page.waitForSelector(".filter-panel");
  await sleep(200);
  await page.keyboard.type("ship");
  await sleep(300);
  await shot("08b-filter-dark");
  await page.keyboard.press("Escape");
  await clickText(".filter-status button", "Clear");

  step("phone width");
  await page.setViewport({ width: 390, height: 780, isMobile: true, hasTouch: true });
  await shot("09-board-phone");
  await page.click(".card-front");
  await page.waitForSelector(".card-dialog");
  await shot("10-card-phone");
  await page.keyboard.press("Escape");
  await page.setViewport({ width: 1280, height: 800 });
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
