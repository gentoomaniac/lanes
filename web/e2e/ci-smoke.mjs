// Short browser check for pull requests (the `smoke` job of .github/workflows/tests.yaml): register,
// log out and log in again, create a board with a list and a card, and open the card. The full
// walk-through is smoke.mjs (`make e2e`). BASE_URL is a running Lanes, CHROME the browser.
import puppeteer from "puppeteer-core";

const baseUrl = process.env.BASE_URL ?? "http://127.0.0.1:15173";
const chrome = process.env.CHROME ?? "/usr/bin/google-chrome-stable";
const email = `ci-${Date.now().toString(36)}@example.com`;
const password = "correct horse battery";
const problems = [];

const browser = await puppeteer.launch({ executablePath: chrome, headless: true, args: ["--no-sandbox"] });
const page = await browser.newPage();
await page.setViewport({ width: 1280, height: 800 });
page.on("console", (message) => {
  // Logged-out visitors get a 401 from GET /api/me.
  if (message.type() === "error" && !message.text().includes("401")) problems.push(`console: ${message.text()}`);
});
page.on("pageerror", (error) => problems.push(`pageerror: ${error.message}`));

const step = (name) => console.log(`- ${name}`);

async function clickText(selector, text) {
  const handle = await page.waitForFunction(
    (selector, text) => [...document.querySelectorAll(selector)].find((el) => el.textContent.includes(text)),
    { timeout: 10000 },
    selector,
    text,
  );
  await handle.asElement().click();
}

async function typeInto(selector, text) {
  await page.waitForSelector(selector);
  await page.type(selector, text);
}

try {
  step("register");
  await page.goto(`${baseUrl}/register`);
  await typeInto('input[autocomplete="name"]', "Ci Smoke");
  await typeInto('input[type="email"]', email);
  await typeInto('input[type="password"]', password);
  await page.click("button.primary");
  await page.waitForSelector(".topbar .avatar");

  step("log out and log in");
  await page.click(".topbar .avatar-button");
  await clickText(".popover .menu-item", "Log out");
  await typeInto('input[type="email"]', email);
  await typeInto('input[type="password"]', password);
  await page.click("button.primary");
  await page.waitForSelector(".topbar .avatar");

  step("create a board with a list and a card");
  await clickText(".tile-create", "Create new board");
  await typeInto(".dialog input[required]", "Smoke board");
  await page.click(".dialog button.primary");
  await page.waitForSelector(".board-page");
  await clickText(".composer-open", "Add a list");
  await typeInto(".add-list .composer-input", "To do");
  await page.keyboard.press("Enter");
  await page.keyboard.press("Escape");
  await clickText(".list-footer .composer-open", "Add a card");
  await typeInto(".list-footer .composer-input", "First card");
  await page.keyboard.press("Enter");
  await page.waitForFunction(() => [...document.querySelectorAll(".card-front")].some((card) => card.textContent.includes("First card")));

  step("open the card");
  await page.click(".card-front");
  await page.waitForSelector(".card-dialog");
  if (!page.url().includes("/c/")) problems.push("the card dialog did not change the URL");
} catch (error) {
  problems.push(`script: ${error.stack}`);
}

await browser.close();
if (problems.length) {
  console.log(`\n${problems.length} problem(s):\n${problems.join("\n")}`);
  process.exit(1);
}
console.log("\nno problems");
