// Browser smoke test: walks through the main flows against a running Lanes (BASE_URL), reports
// console errors and saves screenshots to SHOTS_DIR. Run it with `make e2e`.
//
// The walk-through is a list of steps (steps/index.mjs). E2E_STEPS=chat,theme runs only the steps
// whose id is or contains one of these words, after the steps they need; `node web/e2e/smoke.mjs --list`
// prints the ids.
import { createErrorExpectations, createHelpers, finish, launchBrowser, logStep, watchPage } from "./lib.mjs";
import { runSteps, selectSteps } from "./runner.mjs";
import { createUiHelpers } from "./smoke-ui.mjs";
import { steps } from "./steps/index.mjs";

if (process.argv.includes("--list")) {
  for (const step of steps) console.log(`${step.id.padEnd(28)} ${step.needs.length ? `needs ${step.needs.join(", ")}` : ""}`);
  process.exit(0);
}
let selected;
try {
  selected = selectSteps(steps, process.env.E2E_STEPS);
} catch (error) {
  console.error(error.message);
  process.exit(1);
}

const shotsDir = process.env.SHOTS_DIR ?? `${process.env.HOME}/.cache/trello-work/e2e-shots`;
const problems = [];
const unique = Date.now().toString(36);

const browser = await launchBrowser();
const page = await browser.newPage();
await page.setViewport({ width: 1280, height: 800 });
const { isExpected, expect: expectErrors, expectDuring: expectErrorsDuring } = createErrorExpectations();
watchPage(page, problems, { isExpected });
// The preview server sends the content security policy of nginx; a blocked resource is a problem, whatever the page does with it.
await page.evaluateOnNewDocument(() => {
  document.addEventListener("securitypolicyviolation", (event) => console.error(`CSP violation: ${event.violatedDirective} ${event.blockedURI}`));
});
// The app has its own confirm dialogs; a native one means something still calls window.confirm.
page.on("dialog", (dialog) => {
  problems.push(`native dialog: ${dialog.message()}`);
  void dialog.dismiss();
});

// What the steps share: the browser, the helpers and, as the steps hand them on, their leftovers.
const ctx = {
  browser,
  page,
  problems,
  shotsDir,
  unique,
  email: `e2e-${unique}@example.com`,
  step: logStep,
  expectErrors,
  expectErrorsDuring,
  ...createHelpers(page, { shotsDir }),
};
Object.assign(ctx, createUiHelpers(ctx));

await runSteps(ctx, selected);
await finish(browser, problems);
