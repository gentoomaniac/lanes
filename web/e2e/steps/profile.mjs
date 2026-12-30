// Steps of the personal settings: the avatar, themes, API tokens, the bot icon and the sidebar of the settings pages.
import { baseUrl, boardIdOfPage } from "../lib.mjs";
import { defineStep } from "../runner.mjs";

export const avatar = defineStep("avatar", "avatar: upload in the profile, see it in the top bar and on the card, remove it", ["card-front"], async (ctx) => {
  const { clickText, openSettingsPage, page, photoPath, problems, settle, shot, switchViewport } = ctx;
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
  await settle();
  await shot("05-avatar-board-dark");
  await page.emulateMediaFeatures([{ name: "prefers-color-scheme", value: "light" }]);
  await switchViewport({ width: 390, height: 780, isMobile: true, hasTouch: true });
  await page.waitForSelector(".card-front .card-members .avatar");
  await settle();
  await shot("05-avatar-board-phone");
  await switchViewport({ width: 1280, height: 800 });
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
});

export const themes = defineStep("themes", "themes: pick a preset, edit a custom theme, paste and share one, keep it after a reload", ["card-front"], async (ctx) => {
  const { clickText, openSettingsPage, page, problems, settle, shot } = ctx;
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
    await settle();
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
  Object.assign(ctx, { boardUrl, patchMe, topbarColor, waitForTopbar });
});

export const boardThemes = defineStep("board-themes", "board themes: a board's theme shows on the board only; each person can switch it, and the backgrounds, off", ["themes"], async (ctx) => {
  const { api, boardUrl, page, patchMe, problems, settle, shot, topbarColor, waitForTopbar } = ctx;
  const patchApi = (path, patch) =>
    page.evaluate(
      (path, patch) => fetch(`/api${path}`, { method: "PATCH", headers: { "Content-Type": "application/json", "X-Requested-With": "lanes" }, body: JSON.stringify(patch) }).then((response) => response.status),
      path,
      patch,
    );
  const boardThemePath = `/boards/${await boardIdOfPage(page, api)}`;
  const EMBER_TOPBAR = "rgb(58, 33, 24)";
  const boardBackgroundImage = async () => {
    await page.waitForSelector(".board-page");
    return page.$eval(".board-page", (el) => getComputedStyle(el).backgroundImage);
  };
  const ownBoardBackground = await boardBackgroundImage();
  // Setting it through the API reaches the open board with the live refetch, no reload.
  await patchApi(boardThemePath, { color_theme: "ember" });
  await waitForTopbar(EMBER_TOPBAR);
  await shot("07d-board-theme-light");
  await page.emulateMediaFeatures([{ name: "prefers-color-scheme", value: "dark" }]);
  await settle();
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
});

export const apiTokenPassword = defineStep("api-token-password", "API tokens: a session that did not confirm its password is asked for it", ["register"], async (ctx) => {
  const { browser, clickText, email, openSettingsPage, problems, shotsDir } = ctx;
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
});

// Needs "visibility" for the password it confirmed: tokens are only created within a while of the confirmation.
export const apiTokens = defineStep("api-tokens", "API tokens: create in the profile, use with fetch, revoke, 401", ["visibility"], async (ctx) => {
  const { answerConfirm, clickText, goToSettingsPage, openSettingsPage, page, problems, settle, shot, typeInto } = ctx;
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
  await page.waitForSelector("#api-tokens");
  await settle();
  await showTokens();
  await shot("06c-api-tokens-dark");
  await goToSettingsPage("/settings/preferences");
  await clickText(".settings-page .segmented button", "Light");
  await goToSettingsPage("/settings/applications");
  await clickText("#api-tokens .member-row button", "Revoke");
  await answerConfirm("Revoke token");
  await page.waitForSelector("#api-tokens .member-row", { hidden: true });
  if ((await apiStatus(apiToken)) !== 401) problems.push("revoked API token still works");
});

export const botIcon = defineStep("bot-icon", "bot icon: upload one in the Applications settings; the bot's comment shows the owner's avatar with the bot's icon on the card", ["offline-reading"], async (ctx) => {
  const { api, apiSend, openSettingsPage, page, photoPath, problems, savedBoardPath, savedBoardUrl, shot, typeInto } = ctx;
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
});

export const settingsPages = defineStep("settings-pages", "settings pages: the sidebar leads to every page and marks the current one, back and forward work, it is a menu on a phone", ["card-links"], async (ctx) => {
  const { api, boardId, goToSettingsPage, openSettingsPage, page, problems, shot } = ctx;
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
  const { slug } = (await api(`/boards/${boardId}`)).board;
  if (new URL(page.url()).pathname !== `/b/${slug}`) problems.push(`settings: the close button did not return to the board (${new URL(page.url()).pathname})`);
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
});

export const storage = defineStep("storage", "storage page: files show up with the quota, deleting one frees it and leaves a placeholder, clean up deletes the rest", ["card-links"], async (ctx) => {
  const { answerConfirm, api, apiSend, boardId, clickText, page, problems, shot, switchViewport } = ctx;
  await page.goto(`${baseUrl}/`);
  await page.waitForSelector(".home-section");
  const storageCardId = (await api(`/boards/${boardId}`)).cards[0].id;
  const uploadToCard = (name, size) =>
    page.evaluate(
      async (cardId, name, size) => {
        const form = new FormData();
        form.append("file", new File(["x".repeat(size)], name, { type: "text/plain" }));
        return (await fetch(`/api/cards/${cardId}/attachments`, { method: "POST", headers: { "X-Requested-With": "lanes" }, body: form })).status;
      },
      storageCardId,
      name,
      size,
    );
  await uploadToCard("storage-a.txt", 1000);
  await uploadToCard("storage-b.txt", 2000);
  const storageUsed = async () => (await api("/me")).storage_used_bytes;
  const usedBefore = await storageUsed();
  await page.goto(`${baseUrl}/settings/storage`);
  await page.waitForSelector(".storage-file");
  const fileNames = () => page.$$eval(".storage-file-name", (names) => names.map((name) => name.textContent));
  if (!(await fileNames()).includes("storage-a.txt") || !(await fileNames()).includes("storage-b.txt")) problems.push(`storage: the uploaded files are not listed (${await fileNames()})`);
  if (!(await page.$(".storage-quota"))) problems.push("storage: the quota is not shown");
  await shot("06f-storage-dark");
  await apiSend("PATCH", "/me", { theme: "light" });
  await page.reload();
  await page.waitForSelector(".storage-file");
  await shot("06f-storage-light");
  await switchViewport({ width: 390, height: 780, isMobile: true, hasTouch: true });
  await page.waitForSelector(".storage-file");
  await shot("06f-storage-phone");
  await switchViewport({ width: 1280, height: 800 });
  await page.waitForSelector(".storage-file");
  await apiSend("PATCH", "/me", { theme: "dark" });
  await page.evaluate(() => [...document.querySelectorAll(".storage-file")].find((row) => row.textContent.includes("storage-a.txt")).querySelector("button").click());
  await answerConfirm("Delete");
  await page.waitForFunction(() => ![...document.querySelectorAll(".storage-file-name")].some((name) => name.textContent === "storage-a.txt"));
  if ((await storageUsed()) !== usedBefore - 1000) problems.push(`storage: deleting a 1000 byte file changed the usage from ${usedBefore} to ${await storageUsed()}`);
  const placeholder = (await api(`/cards/${storageCardId}`)).attachments.find((file) => file.filename === "storage-a.txt");
  if (!placeholder?.is_deleted) problems.push("storage: the deleted file left no placeholder on the card");
  await page.select(".storage-cleanup select", "date");
  const tomorrow = new Date(Date.now() + 24 * 3600 * 1000).toISOString().slice(0, 10);
  await page.$eval(
    '.storage-cleanup input[type="date"]',
    (input, day) => {
      Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value").set.call(input, day);
      input.dispatchEvent(new Event("input", { bubbles: true }));
    },
    tomorrow,
  );
  await clickText(".storage-cleanup button", "Clean up");
  await page.waitForSelector(".confirm-dialog");
  await page.click(".confirm-dialog .danger-solid");
  await page.waitForSelector(".confirm-dialog", { hidden: true });
  // Photos that a board uses are left out of a clean up; everything else is gone.
  await page.waitForFunction(() => [...document.querySelectorAll(".storage-file")].every((row) => row.textContent.includes("Board photo")));
  const photoBytes = (await api("/me/files")).items.reduce((sum, file) => sum + file.size_bytes, 0);
  if ((await storageUsed()) !== photoBytes) problems.push(`storage: after the clean up ${await storageUsed()} bytes are used, the photos have ${photoBytes}`);
  await page.goto(`${baseUrl}/`);
  await page.waitForSelector(".home-section");
});
