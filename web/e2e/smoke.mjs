// Browser smoke test: walks through the main flows against a running Lanes (BASE_URL), reports
// console errors and saves screenshots to SHOTS_DIR. Run it with `make e2e`.
import { mkdirSync } from "node:fs";
import puppeteer from "puppeteer-core";

const baseUrl = process.env.BASE_URL ?? "http://127.0.0.1:15173";
const shotsDir = process.env.SHOTS_DIR ?? `${process.env.HOME}/.cache/trello-work/dev-frontend/shots`;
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
