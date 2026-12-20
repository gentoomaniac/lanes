// Steps of the login and the session: the app shell, the login page, registering, linked accounts, signing out everywhere.
import { baseUrl, submitLoginForm } from "../lib.mjs";
import { defineStep } from "../runner.mjs";
import { decodeSecret, totpCode } from "../totp.mjs";

export const manifest = defineStep("manifest", "web app manifest and icons", [], async (ctx) => {
  const { page, problems } = ctx;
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
}, { expects: [/401/] });

export const serviceWorker = defineStep("service-worker", "service worker: shell offline, API never from the cache", ["manifest"], async (ctx) => {
  const { page, problems, setOffline, shot } = ctx;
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
}, { expects: [/401/] });

export const loginProviders = defineStep("login-providers", "login page with the configured providers", [], async (ctx) => {
  const { page, problems, settle, shot, switchViewport } = ctx;
  await page.goto(`${baseUrl}/login`);
  await page.waitForSelector(".provider-row");
  const providerLabels = await page.$$eval(".provider-row a", (links) => links.map((link) => link.getAttribute("aria-label")));
  const wantedLabels = ["Sign in with Corporate SSO", "Sign in with Google", "Sign in with GitHub"];
  if (JSON.stringify(providerLabels) !== JSON.stringify(wantedLabels)) problems.push(`login page buttons: ${JSON.stringify(providerLabels)}`);
  if (!(await page.$(".auth-divider"))) problems.push("login page: no divider between the provider buttons and the form");
  await shot("00b-login-providers-light");
  await page.emulateMediaFeatures([{ name: "prefers-color-scheme", value: "dark" }]);
  await settle();
  await shot("00b-login-providers-dark");
  await page.emulateMediaFeatures([{ name: "prefers-color-scheme", value: "light" }]);
  await switchViewport({ width: 390, height: 780, isMobile: true, hasTouch: true });
  await page.waitForSelector(".provider-row");
  await settle();
  await shot("00b-login-providers-phone");
  await switchViewport({ width: 1280, height: 800 });
  await page.waitForSelector(".provider-row");
}, { expects: [/401/] });

export const register = defineStep("register", "register", [], async (ctx) => {
  const { email, page, shot, typeInto } = ctx;
  await page.goto(`${baseUrl}/register`);
  await typeInto('input[autocomplete="name"]', "Erin E2E");
  await typeInto('input[type="email"]', email);
  await typeInto('input[type="password"]', "correct horse battery");
  await shot("00-register");
  await page.click("button.primary");
  await page.waitForSelector(".topbar .avatar");
}, { expects: [/401/] });

export const logoutLoginPage = defineStep("logout-login-page", "login page after a logout is the same as a fresh one: provider buttons, links, text", ["register"], async (ctx) => {
  const { browser, clickText, email, problems, shotsDir } = ctx;
  const loggedOut = await browser.createBrowserContext();
  const loggedOutPage = await loggedOut.newPage();
  await loggedOutPage.goto(`${baseUrl}/login`);
  await submitLoginForm(loggedOutPage, { email, password: "correct horse battery" });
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
});

export const linkedAccounts = defineStep("linked-accounts", "linked accounts: the profile offers Link for each provider with its mark, and a refused provider login leads there", ["card-front"], async (ctx) => {
  const { browser, email, openSettingsPage, page, problems, settle, shot, shotsDir, switchViewport } = ctx;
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
  // The provider's name arrives with the registration info, after the message first shows.
  const isGoogleNamed = await linkPage.waitForFunction(() => document.querySelector(".form-error")?.textContent.includes("link Google in your profile"), { timeout: 5000 }).then(() => true, () => false);
  if (!isGoogleNamed) problems.push(`link_required message: ${await linkPage.$eval(".form-error", (el) => el.textContent)}`);
  await submitLoginForm(linkPage, { email, password: "correct horse battery" });
  await linkPage.waitForSelector(".linked-account.highlighted");
  if ((await linkPage.$eval(".linked-account.highlighted", (row) => row.textContent)) !== "GoogleLink") problems.push("the highlighted row is not the Google one");
  await linkPage.screenshot({ path: `${shotsDir}/05-linked-accounts-highlight-light.png` });
  await linkPage.emulateMediaFeatures([{ name: "prefers-color-scheme", value: "dark" }]);
  await settle(linkPage);
  await linkPage.screenshot({ path: `${shotsDir}/05-linked-accounts-highlight-dark.png` });
  await switchViewport({ width: 390, height: 780, isMobile: true, hasTouch: true }, linkPage);
  await linkPage.waitForSelector(".linked-account.highlighted");
  await settle(linkPage);
  await linkPage.screenshot({ path: `${shotsDir}/05-linked-accounts-highlight-phone.png` });
  if (!linkPage.url().endsWith("/settings/profile?link=google#linked-accounts")) problems.push(`after the password login: ${linkPage.url()}`);
  await linkContext.close();
  await page.goto(boardPageUrl);
  await page.waitForSelector(".card-front");
});

export const signOutEverywhere = defineStep("sign-out-everywhere", "sign out everywhere: the security page button asks for the password and ends the session of a second browser too", ["card-front"], async (ctx) => {
  const { apiSend, browser, clickText, openSettingsPage, problems, shotsDir, switchViewport, unique } = ctx;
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
  await openSettingsPage("/settings/security", leaverPage);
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
});

export const sessions = defineStep("sessions", "sessions: the security page lists the devices, and signing one out ends that browser's session", ["card-front"], async (ctx) => {
  const { apiSend, browser, clickText, openSettingsPage, problems, settle, shotsDir, switchViewport, unique } = ctx;
  const ownerContext = await browser.createBrowserContext();
  const ownerPage = await ownerContext.newPage();
  ownerPage.on("pageerror", (error) => problems.push(`sessions owner pageerror: ${error.message}`));
  await ownerPage.goto(`${baseUrl}/register`);
  const owner = { email: `sessions-${unique}@example.com`, name: "Sessions", password: "correct horse battery" };
  await apiSend("POST", "/auth/register", owner, ownerPage);
  const otherContext = await browser.createBrowserContext();
  const otherPage = await otherContext.newPage();
  otherPage.on("pageerror", (error) => problems.push(`sessions other pageerror: ${error.message}`));
  await otherPage.goto(`${baseUrl}/login`);
  await apiSend("POST", "/auth/login", { email: owner.email, password: owner.password }, otherPage);
  await otherPage.goto(`${baseUrl}/`);
  await otherPage.waitForSelector(".topbar .avatar-button");
  await ownerPage.goto(`${baseUrl}/`);

  await openSettingsPage("/settings/security", ownerPage);
  await ownerPage.waitForSelector("#sessions .member-row");
  const rows = await ownerPage.$$eval("#sessions .member-row", (found) => found.map((row) => ({ text: row.textContent, hasButton: !!row.querySelector("button") })));
  const thisDevice = rows.filter((row) => row.text.includes("This device"));
  if (rows.length !== 2 || thisDevice.length !== 1 || thisDevice[0].hasButton || rows.filter((row) => row.hasButton).length !== 1) problems.push(`sessions list: ${JSON.stringify(rows)}`);
  await ownerPage.screenshot({ path: `${shotsDir}/05i-sessions-light.png` });
  await ownerPage.emulateMediaFeatures([{ name: "prefers-color-scheme", value: "dark" }]);
  await settle(ownerPage);
  await ownerPage.screenshot({ path: `${shotsDir}/05i-sessions-dark.png` });
  await ownerPage.emulateMediaFeatures([{ name: "prefers-color-scheme", value: "light" }]);
  await switchViewport({ width: 390, height: 780, isMobile: true, hasTouch: true }, ownerPage);
  await ownerPage.waitForSelector("#sessions .member-row");
  await settle(ownerPage);
  await ownerPage.screenshot({ path: `${shotsDir}/05i-sessions-phone.png` });

  await clickText("#sessions .member-row button", "Sign out", ownerPage);
  await ownerPage.waitForFunction(() => [...document.querySelectorAll(".confirm-dialog h2")].some((h) => h.textContent === "Confirm your password"));
  await ownerPage.type(".confirm-dialog input[type=password]", owner.password);
  await clickText(".confirm-dialog button", "Confirm", ownerPage);
  await ownerPage.waitForFunction(() => document.querySelectorAll("#sessions .member-row").length === 1, { timeout: 10000 });
  await otherPage.waitForFunction(() => location.pathname === "/login", { timeout: 15000 });
  await ownerContext.close();
  await otherContext.close();
});

export const twoFactor = defineStep("two-factor", "two-step verification: set up on the security page, log out, log in with the code, then with a recovery code, turn it off", ["card-front"], async (ctx) => {
  const { apiSend, browser, clickText, clickWhenStable, openSettingsPage, page: adminPage, problems, settle, shotsDir, switchViewport, unique } = ctx;
  // The admin makes the person: sign-ups are limited per address and the other steps use most of them.
  const person = { email: `two-factor-${unique}@example.com`, name: "Two Step", password: "correct horse battery" };
  const temporaryPassword = "temporary-pass";
  await apiSend("POST", "/admin/users", { email: person.email, name: person.name, password: temporaryPassword }, adminPage);
  const context = await browser.createBrowserContext();
  const page = await context.newPage();
  page.on("pageerror", (error) => problems.push(`two-factor pageerror: ${error.message}`));
  await page.goto(`${baseUrl}/login`);
  await apiSend("POST", "/auth/login", { email: person.email, password: temporaryPassword }, page);
  await apiSend("PATCH", "/me", { current_password: temporaryPassword, password: person.password }, page);
  await page.goto(`${baseUrl}/`);
  await openSettingsPage("/settings/security", page);
  const confirmPassword = async () => {
    await page.waitForFunction(() => [...document.querySelectorAll(".confirm-dialog h2")].some((h) => h.textContent === "Confirm your password"));
    await page.type(".confirm-dialog input[type=password]", person.password);
    await clickText(".confirm-dialog button", "Confirm", page);
    await page.waitForFunction(() => ![...document.querySelectorAll(".confirm-dialog h2")].some((h) => h.textContent === "Confirm your password"));
  };
  const logOut = async () => {
    await page.click(".topbar .avatar-button");
    await clickText(".popover .menu-item", "Log out", page);
    await page.waitForSelector('input[type="email"]');
  };
  // The codes of the app: the setup used this 30 second step, so the next logins use the next one, which the server accepts too.
  const nextStepCode = (secret) => totpCode(secret, Date.now() + 30000);

  // Set up: the password, then the dialog with the QR code and the key, then the first code.
  // The security page loads the status of the account after it opens; the button is there once that is in.
  await clickWhenStable("#two-factor button.primary", { target: page });
  await confirmPassword();
  await page.waitForSelector(".confirm-dialog svg.qr-code path");
  const shapes = await page.$eval(".confirm-dialog svg.qr-code path", (path) => path.getAttribute("d"));
  if (!/^(M\d+,\d+h1v1h-1z)+$/.test(shapes)) problems.push("two-factor: the QR code is not made of squares only");
  const key = await page.$eval('.confirm-dialog input[aria-label="Setup key"]', (input) => input.value);
  const secret = decodeSecret(key);
  if (secret.length !== 20) problems.push(`two-factor: the key "${key}" is ${secret.length} bytes`);
  await page.screenshot({ path: `${shotsDir}/05j-two-factor-setup.png` });
  await page.type('.confirm-dialog input[autocomplete="one-time-code"]', totpCode(secret));
  await clickText(".confirm-dialog button", "Turn on", page);
  await page.waitForSelector(".recovery-codes li");
  const recoveryCodes = await page.$$eval(".recovery-codes li", (items) => items.map((item) => item.textContent));
  if (recoveryCodes.length !== 10 || recoveryCodes.some((code) => !/^[A-Z2-7]{4}(-[A-Z2-7]{4}){3}$/.test(code))) problems.push(`two-factor: recovery codes ${JSON.stringify(recoveryCodes)}`);
  await page.screenshot({ path: `${shotsDir}/05j-two-factor-recovery-codes.png` });
  // The codes are shown once: nothing closes the dialog before they are saved.
  await page.keyboard.press("Escape");
  await settle(page);
  if (!(await page.$(".recovery-codes"))) problems.push("two-factor: Escape closed the dialog of the recovery codes");
  if (!(await page.$eval(".confirm-dialog .dialog-footer button", (button) => button.disabled))) problems.push("two-factor: Close is enabled before the codes were saved");
  await page.click('.confirm-dialog input[type="checkbox"]');
  await clickText(".confirm-dialog button", "Close", page);
  await page.waitForFunction(() => document.querySelector("#two-factor")?.textContent.includes("is on"));

  // Log out, and log in with the password and the code of the next step.
  await logOut();
  await submitLoginForm(page, { email: person.email, password: person.password });
  await page.waitForSelector('input[autocomplete="one-time-code"]');
  await page.screenshot({ path: `${shotsDir}/05j-two-factor-login.png` });
  await page.type('input[autocomplete="one-time-code"]', nextStepCode(secret));
  await page.click("button.primary");
  await page.waitForSelector(".topbar .avatar-button");

  // Log in again with a recovery code: it works once, and the page says how many are left.
  await logOut();
  await submitLoginForm(page, { email: person.email, password: person.password });
  await page.waitForSelector('input[autocomplete="one-time-code"]');
  await clickText(".auth-card button", "Use a recovery code", page);
  await page.type('.auth-card input[autocapitalize="characters"]', recoveryCodes[0].toLowerCase());
  await page.click("button.primary");
  await page.waitForSelector(".topbar .avatar-button");
  await page.waitForFunction(() => [...document.querySelectorAll('[role="status"]')].some((notice) => notice.textContent.includes("You used a recovery code. 9 are left.")));
  await page.screenshot({ path: `${shotsDir}/05j-two-factor-recovery-notice.png` });
  await clickText('[role="status"] button', "OK", page);

  // Turn it off with another recovery code (the app codes of this step and the next are spent), after the password.
  await openSettingsPage("/settings/security", page);
  await page.waitForFunction(() => document.querySelector("#two-factor")?.textContent.includes("9 recovery codes are left"));
  await switchViewport({ width: 390, height: 780, isMobile: true, hasTouch: true }, page);
  await page.waitForSelector("#two-factor button");
  await clickText("#two-factor button", "Turn off", page);
  await page.waitForSelector(".confirm-dialog input");
  await page.type(".confirm-dialog input", recoveryCodes[1]);
  await page.screenshot({ path: `${shotsDir}/05j-two-factor-turn-off-phone.png` });
  await clickText(".confirm-dialog button", "Turn off", page);
  await confirmPassword();
  await page.waitForFunction(() => document.querySelector("#two-factor")?.textContent.includes("is off"));

  // The login asks for the password alone again.
  await logOut();
  await submitLoginForm(page, { email: person.email, password: person.password });
  await page.waitForSelector(".topbar .avatar-button");
  await context.close();
});

export const personalExport = defineStep("personal-export", "personal export: the security page downloads the file, which holds the person's data and nothing of a second person", ["admin-creates-user"], async (ctx) => {
  const { apiSend, browser, clickText, email, openSettingsPage, problems, settle, shotsDir, switchViewport, unique } = ctx;
  // The exporter is the first account, in a browser of its own. The second person is the user the admin step made:
  // registrations are limited per address, and the earlier steps used most of them.
  const exporterContext = await browser.createBrowserContext();
  const exporterPage = await exporterContext.newPage();
  exporterPage.on("pageerror", (error) => problems.push(`export pageerror: ${error.message}`));
  await exporterPage.goto(`${baseUrl}/login`);
  const password = "correct horse battery";
  const exporter = await apiSend("POST", "/auth/login", { email, password }, exporterPage);
  const second = { email: `created-${unique}@example.com`, name: "Carl Created" };
  const users = await exporterPage.evaluate(async () => (await fetch("/api/admin/users")).json());
  second.id = users.find((user) => user.email === second.email)?.id;
  if (!second.id) problems.push(`export: no user ${second.email}`);

  // A board of the exporter with the second person on it and a comment of the exporter.
  const board = await apiSend("POST", "/boards", { title: "Export board" }, exporterPage);
  await apiSend("POST", `/boards/${board.id}/members`, { user_id: second.id, role: "editor" }, exporterPage);
  const list = await apiSend("POST", `/boards/${board.id}/lists`, { title: "Todo" }, exporterPage);
  const card = await apiSend("POST", `/lists/${list.id}/cards`, { title: "Plan" }, exporterPage);
  await apiSend("POST", `/cards/${card.id}/comments`, { body: "the exporter's own words" }, exporterPage);

  await exporterPage.goto(`${baseUrl}/`);
  await openSettingsPage("/settings/security", exporterPage);
  await exporterPage.waitForSelector("#personal-export button");
  await (await exporterPage.$("#personal-export")).screenshot({ path: `${shotsDir}/05i2-personal-export-light.png` });
  await exporterPage.emulateMediaFeatures([{ name: "prefers-color-scheme", value: "dark" }]);
  await settle(exporterPage);
  await (await exporterPage.$("#personal-export")).screenshot({ path: `${shotsDir}/05i2-personal-export-dark.png` });
  await exporterPage.emulateMediaFeatures([{ name: "prefers-color-scheme", value: "light" }]);

  // The first answer is the request for the password; the file is the answer after it.
  const download = exporterPage.waitForResponse((response) => response.url().includes("/api/me/export") && response.status() === 200, { timeout: 15000 });
  download.catch(() => {});
  await clickText("#personal-export button", "Download my data", exporterPage);
  await exporterPage.waitForFunction(() => [...document.querySelectorAll(".confirm-dialog h2")].some((h) => h.textContent === "Confirm your password"));
  await exporterPage.type(".confirm-dialog input[type=password]", password);
  await clickText(".confirm-dialog button", "Confirm", exporterPage);
  const text = await (await download).text();
  await exporterPage.waitForFunction(() => document.querySelector("#personal-export [role=status]")?.textContent.startsWith("Downloaded"), { timeout: 10000 });
  await settle(exporterPage);
  await (await exporterPage.$("#personal-export")).screenshot({ path: `${shotsDir}/05i2-personal-export-done-light.png` });
  await switchViewport({ width: 390, height: 780, isMobile: true, hasTouch: true }, exporterPage);
  await exporterPage.waitForSelector("#personal-export button");
  await settle(exporterPage);
  await (await exporterPage.$("#personal-export")).screenshot({ path: `${shotsDir}/05i2-personal-export-phone.png` });

  const file = JSON.parse(text);
  const comments = (file.comments ?? []).map((comment) => comment.body);
  const memberships = (file.board_memberships ?? []).map((membership) => `${membership.title}:${membership.role}`);
  if (file.format !== "lanes-personal-export" || file.version !== 1 || file.meta?.complete !== true) problems.push(`export header: ${JSON.stringify([file.format, file.version, file.meta])}`);
  if (file.account?.email !== email || file.account?.id !== exporter.id) problems.push(`export account: ${JSON.stringify(file.account)}`);
  if (!comments.includes("the exporter's own words")) problems.push(`export comments: ${JSON.stringify(comments)}`);
  if (!memberships.includes("Export board:owner")) problems.push(`export memberships: ${JSON.stringify(memberships)}`);
  for (const forbidden of [second.email, second.name, second.id]) {
    if (forbidden && text.includes(forbidden)) problems.push(`the export holds ${JSON.stringify(forbidden)} of the second person`);
  }
  await apiSend("DELETE", `/boards/${board.id}`, undefined, exporterPage);
  await exporterContext.close();
});
