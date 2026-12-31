// Short browser check for pull requests (the `smoke` job of .github/workflows/tests.yaml): register,
// log out and log in again, create a board with a list and a card, and open the card. The full
// walk-through is smoke.mjs (`make e2e`). BASE_URL is a running Lanes, CHROME the browser.
import { createHelpers, finish, launchBrowser, logStep, registerThroughForm, submitLoginForm, watchPage } from "./lib.mjs";

const user = { name: "Ci Smoke", email: `ci-${Date.now().toString(36)}@example.com`, password: "correct horse battery" };
const problems = [];

const browser = await launchBrowser();
const page = await browser.newPage();
await page.setViewport({ width: 1280, height: 800 });
// Logged-out visitors get a 401 from GET /api/me.
watchPage(page, problems, { isExpected: (text) => text.includes("401") });
const { clickText, typeInto } = createHelpers(page);

try {
  logStep("register");
  await registerThroughForm(page, user);

  logStep("log out and log in");
  await page.click(".topbar .avatar-button");
  await clickText(".popover .menu-item", "Log out");
  await submitLoginForm(page, user);
  await page.waitForSelector(".topbar .avatar");

  logStep("create a board with a list and a card");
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

  logStep("open the card");
  await page.click(".card-front");
  await page.waitForSelector(".card-dialog");
  // A member's card address is /b/<slug>/<number>; BoardPage replaces the id form with it once the board is loaded.
  await page
    .waitForFunction(() => /^\/b\/[^/]+\/(\d+|c\/[^/]+)$/.test(location.pathname), { timeout: 5000 })
    .catch(() => problems.push(`the card dialog did not change the URL (${page.url()})`));
} catch (error) {
  problems.push(`script: ${error.stack}`);
}

await finish(browser, problems);
