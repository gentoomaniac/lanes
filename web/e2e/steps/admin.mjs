// Steps of the server settings for administrators.
import { baseUrl, waitUntil } from "../lib.mjs";
import { defineStep } from "../runner.mjs";

export const linkTypesTab = defineStep("link-types-tab", "link types tab of the server settings", ["register"], async (ctx) => {
  const { clickText, goToSettingsPage, page, problems, shot } = ctx;
  // The viewport change reloads the page; the locator waits for the button and clicks again if it is gone.
  await page.locator(".topbar .avatar-button").click();
  await clickText(".popover .menu-item", "Server settings");
  await page.waitForSelector(".settings-nav");
  await goToSettingsPage("/admin/link-types");
  await page.waitForSelector(".link-type-row");
  if ((await page.$$(".link-type-row")).length !== 3) problems.push("link types: the seeded types are not listed");
  await shot("05i-link-types-light");
});

export const ssoGuides = defineStep("sso-guides", "single sign-on tab: the setup guides", ["link-types-tab"], async (ctx) => {
  const { goToSettingsPage, page, problems, shot } = ctx;
  await goToSettingsPage("/admin/sso");
  await page.waitForSelector(".setup-guide");
  const guideCount = (await page.$$(".setup-guide")).length;
  if (guideCount !== 3) problems.push(`single sign-on tab: ${guideCount} setup guides, want 3`);
  await page.$$eval(".setup-guide", (guides) => guides.forEach((guide) => (guide.open = true)));
  const redirectShown = await page.$$eval(".setup-guide code", (codes) => codes.some((code) => code.textContent?.endsWith("/api/auth/oidc/callback")));
  if (!redirectShown) problems.push("single sign-on tab: the guides do not show the redirect address");
  await shot("05j-sso-guides-light");
});

// Needs "visibility" for the password it confirmed: server settings only ask for it again after a while.
export const serverInvite = defineStep("server-invite", "server settings: invite mode, an invite link for the team, a new user registers with it", ["themes", "visibility"], async (ctx) => {
  const { api, apiSend, browser, clickText, goToSettingsPage, page, problems, shot, shotsDir, unique, waitForTopbar } = ctx;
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
  if (!(await waitUntil(async () => (await api("/admin/settings")).registration_mode === "invite"))) problems.push("admin: the registration mode was not saved");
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
  if (!(await waitUntil(async () => (await api("/admin/settings")).default_color_theme === ""))) problems.push("admin: the default colour theme was not reset");
});

export const adminCreatesUser = defineStep("admin-creates-user", "admin creates a user who must change the password", ["server-invite"], async (ctx) => {
  const { browser, clickText, goToSettingsPage, page, problems, shot, shotsDir, unique, waitForText } = ctx;
  await goToSettingsPage("/admin/users");
  await page.waitForSelector(".user-row");
  await page.type('.invite-form input:not([type])', "Carl Created");
  await page.type('.invite-form input[type="email"]', `created-${unique}@example.com`);
  await page.type('.invite-form input[autocomplete="off"]', "temporary-pass");
  await clickText(".invite-form button", "Create user");
  await waitForText(".user-row", `created-${unique}@example.com`);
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
});

export const adminEmail = defineStep("admin-email", "admin email settings and the password reset pages", ["admin-creates-user"], async (ctx) => {
  const { browser, goToSettingsPage, page, problems, shot, shotsDir } = ctx;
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
  // The unsubscribe page of the mail copies: opening it changes nothing, the button asks, a forged link is refused.
  await forgotPage.goto(`${baseUrl}/unsubscribe?token=not-a-real-token`);
  await forgotPage.waitForSelector("button.primary");
  await forgotPage.click("button.primary");
  await forgotPage.waitForSelector(".form-error");
  await forgotPage.screenshot({ path: `${shotsDir}/05p-unsubscribe-invalid.png` });
  // The same for the link of the summary email.
  await forgotPage.goto(`${baseUrl}/unsubscribe?token=not-a-real-token&scope=summary`);
  await forgotPage.waitForSelector("button.primary");
  if (!(await forgotPage.$eval("h1", (el) => el.textContent.includes("summary")))) problems.push("unsubscribe page: the summary link does not say it is for the summary");
  await forgotPage.click("button.primary");
  await forgotPage.waitForSelector(".form-error");
  await forgotPage.close();
});

export const adminSso = defineStep("admin-sso", "admin single sign-on settings: providers fixed by the environment, the secret is write-only", ["admin-email"], async (ctx) => {
  const { api, apiSend, clickText, goToSettingsPage, page, problems, shot } = ctx;
  // The stack sets the providers in the environment (see run.sh), so their fields are fixed; only
  // the generic provider's secret is stored here.
  await goToSettingsPage("/admin/sso");
  await page.waitForSelector(".admin-section");
  if ((await page.$$(".admin-section")).length !== 4) problems.push("single sign-on tab: want a form for each of the three providers and one for teams from groups");
  if (!(await page.$eval('input[placeholder="https://id.example.com/realms/main"]', (el) => el.disabled))) problems.push("single sign-on tab: the issuer from the environment can be edited");
  await page.type('.admin-section input[type="password"]', "e2e-secret");
  await clickText(".admin-section button", "Save");
  await page.waitForSelector(".form-ok");
  const oidcSettings = await api("/admin/settings");
  if (!oidcSettings.oidc_enabled || !oidcSettings.google_enabled || !oidcSettings.github_enabled) problems.push("admin: a configured login provider is not enabled");
  if (!oidcSettings.oidc_client_secret_set || JSON.stringify(oidcSettings).includes("e2e-secret")) problems.push("admin: the single sign-on secret was not saved, or is shown");
  await shot("05s-admin-sso-light");
  await apiSend("PATCH", "/admin/settings", { oidc_client_secret: "" });

  // Teams from groups: the claim and one mapping to a team are saved with the groups form's own button.
  await apiSend("POST", "/teams", { name: "E2E groups" });
  await page.reload();
  await page.waitForSelector('input[placeholder="groups"]');
  await page.type('input[placeholder="groups"]', "groups");
  await clickText("button", "Add mapping");
  await page.type('input[aria-label="Group"]', "e2e-staff");
  await page.locator('form:has(input[placeholder="groups"]) button.primary').click();
  await page.waitForSelector('form:has(input[placeholder="groups"]) .form-ok');
  const groupMappings = await api("/admin/oidc/group-mappings");
  if ((await api("/admin/settings")).oidc_groups_claim !== "groups" || groupMappings.mappings.length !== 1 || groupMappings.mappings[0].group !== "e2e-staff") {
    problems.push("single sign-on tab: the groups claim and its mapping were not saved");
  }
  await shot("05t-admin-sso-groups-light");
  await apiSend("PATCH", "/admin/settings", { oidc_groups_claim: "" });
  await apiSend("PUT", "/admin/oidc/group-mappings", { mappings: [] });
});

export const adminAuditLog = defineStep("admin-audit-log", "admin audit log tab lists the setting changes, without secrets", ["server-invite", "admin-creates-user", "admin-email", "admin-sso"], async (ctx) => {
  const { goToSettingsPage, page, problems, shot } = ctx;
  await page.goto(`${baseUrl}/admin`);
  await page.waitForSelector(".settings-nav");
  await goToSettingsPage("/admin/audit-log");
  await page.waitForSelector(".admin-audit tbody tr");
  const auditText = await page.$eval(".admin-audit tbody", (el) => el.textContent);
  if (!auditText.includes("setting.changed") || !auditText.includes("oidc_client_secret")) problems.push("audit log: the tab does not list the recent setting changes");
  if (auditText.includes("e2e-secret")) problems.push("audit log: a secret is shown");
  await shot("05t-admin-audit-light");
});

export const adminOverview = defineStep("admin-overview", "server settings: /admin opens the overview, the close button leaves them", ["register"], async (ctx) => {
  const { page } = ctx;
  await page.goto(`${baseUrl}/admin`);
  await page.waitForFunction(() => location.pathname === "/admin/overview");
  await page.waitForSelector(".overview-list");
  const overviewText = await page.$eval(".overview-list", (el) => el.textContent);
  for (const label of ["Seen", "Logins, 24 h", "Notifications", "Push, 7 days", "Mail, 7 days"]) {
    if (!overviewText.includes(label)) ctx.problems.push(`admin overview: no "${label}" row`);
  }
  await page.click(".settings-close");
  await page.waitForFunction(() => !location.pathname.startsWith("/admin"));
});

export const adminBoards = defineStep("admin-boards", "admin boards tab: find a board, archive and restore it, join it", ["server-invite", "card-links"], async (ctx) => {
  const { api, clickText, filterBoardsByUser, goToSettingsPage, page, problems, shot } = ctx;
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
});

export const smtpPassword = defineStep("smtp-password", "server settings: saving the SMTP host asks for the password", ["register"], async (ctx) => {
  const { api, browser, clickText, email, goToSettingsPage, problems } = ctx;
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
  if (!(await waitUntil(async () => (await api("/admin/settings")).smtp_host === "smtp.example.com"))) problems.push("admin: the SMTP host was not saved after the password prompt");
  await adminContext.close();
});

export const serverSettingsDark = defineStep("server-settings-dark", "server settings in dark", ["server-invite"], async (ctx) => {
  const { filterBoardsByUser, goToSettingsPage, page, shot, shotsDir } = ctx;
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
});
