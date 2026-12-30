// Steps of the board settings and of who may do what on a board: background, archive, deleting, people, visibility, templates.
import { baseUrl, boardIdOfPage, registerThroughForm, sleep, waitUntil } from "../lib.mjs";
import { defineStep } from "../runner.mjs";
import { TimeoutError } from "puppeteer-core";

export const boardBackgroundArchive = defineStep("board-background-archive", "board settings: background, archive and restore", ["card-links"], async (ctx) => {
  const { api, boardId, clickText, closeBoardSettings, goToBoardSettingsPage, openBoardSettings, page, photoPath, problems, shot, waitForApi } = ctx;
  await openBoardSettings("background");
  const gradientSaved = waitForApi("PATCH", "/boards/");
  await page.click('.settings-page [aria-label="Background gradient ocean"]');
  await gradientSaved;
  await (await page.$('input[aria-label="Upload background photo"]')).uploadFile(photoPath);
  // The settings page has no board background, so the saved one is read from the API.
  const boardBackground = async () => (await api(`/boards/${boardId}`)).board.background;
  const waitForBackground = async (isWanted) => {
    if (!(await waitUntil(async () => isWanted(await boardBackground()), { timeoutMs: 10000 }))) problems.push("board settings: the background did not change");
  };
  await waitForBackground((background) => background.startsWith("image:"));
  // Uploaded photos stay as tiles next to the colours; the one in use cannot be removed.
  await page.waitForSelector(".settings-page .swatch-photo");
  await (await page.$('input[aria-label="Upload background photo"]')).uploadFile(photoPath);
  await page.waitForFunction(() => document.querySelectorAll(".settings-page .swatch-photo").length === 2);
  const photoTiles = await page.$$eval(".settings-page .swatch-photo", (tiles) =>
    tiles.map((tile) => ({ isSelected: tile.querySelector(".swatch").classList.contains("selected"), hasRemove: !!tile.querySelector(".swatch-remove") })),
  );
  if (photoTiles.filter((tile) => tile.isSelected && tile.hasRemove).length !== 0 || photoTiles.filter((tile) => !tile.isSelected && tile.hasRemove).length !== 1) {
    problems.push(`background photo tiles: ${JSON.stringify(photoTiles)}`);
  }
  await shot("05b-settings");
  await page.evaluate(() => (document.documentElement.dataset.theme = "dark"));
  await shot("08i-settings-photos-dark");
  await page.evaluate(() => (document.documentElement.dataset.theme = "light"));
  await goToBoardSettingsPage("link-types");
  await page.waitForFunction(() => document.querySelector(".settings-page h1")?.textContent === "Link types");
  await shot("05b2-settings-link-types");
  await closeBoardSettings();
  // Switching to a touch viewport reloads the page, so the phone shot opens the settings again.
  await page.setViewport({ width: 390, height: 780, isMobile: true, hasTouch: true });
  await openBoardSettings("background");
  await page.waitForSelector(".settings-page .swatch-photo");
  await shot("09b-settings-photos-phone");
  await closeBoardSettings();
  await page.setViewport({ width: 1280, height: 800 });
  // Choosing the other photo makes it the background, and the one that is not in use can go.
  await openBoardSettings("background");
  await page.waitForSelector(".settings-page .swatch-photo");
  const backgroundBefore = await boardBackground();
  await page.click(".settings-page .swatch-photo:has(.swatch-remove) .swatch");
  await waitForBackground((background) => background !== backgroundBefore);
  await page.waitForSelector(".settings-page .swatch-photo:not(:has(.swatch.selected)) .swatch-remove");
  await page.click(".settings-page .swatch-photo .swatch-remove");
  await page.waitForFunction(() => document.querySelectorAll(".settings-page .swatch-photo").length === 1);
  await closeBoardSettings();
  // The archive lane is a board setting, off until an editor switches it on.
  if (await page.$(".archive-lane")) problems.push("archive lane: shown before it was switched on");
  await openBoardSettings("archive");
  await clickText(".settings-page .switch-row", "Show archive lane");
  await closeBoardSettings();
  await page.waitForSelector(".archive-lane");
  const openLists = async () => (await page.$$(".list:not(.archive)")).length;
  await page.click(".list-slot:nth-child(3) .icon-button");
  await clickText(".popover .menu-item", "Archive this list");
  await page.waitForSelector(".archive-lane .archive-lane-list");
  if ((await openLists()) !== 2) problems.push("archiving the third list did not remove it");
  await shot("05c-archived");
  await clickText(".archive-lane .archive-lane-list button", "Restore");
  await page.waitForFunction(() => document.querySelectorAll(".list:not(.archive)").length === 3);
});

export const deleteArchivedList = defineStep("delete-archived-list", "delete an archived list for good from the archive lane", ["board-background-archive"], async (ctx) => {
  const { answerConfirm, api, boardId, clickText, page, problems } = ctx;
  await page.click(".list-slot:nth-child(3) .icon-button");
  await clickText(".popover .menu-item", "Archive this list");
  await page.waitForSelector(".archive-lane .archive-lane-list");
  await clickText(".archive-lane .archive-lane-list button", "Delete for good");
  await answerConfirm("Delete list");
  await page.waitForFunction(() => !document.querySelector(".archive-lane .archive-lane-list"));
  if ((await api(`/boards/${boardId}`)).lists.length !== 2) problems.push("deleted list is still on the board");
});

export const archiveLaneAndPanel = defineStep("archive-lane-and-panel", "archive lane and panel: a card moves into the lane, restore it and delete one for good from the panel", ["delete-archived-list"], async (ctx) => {
  const { answerConfirm, api, apiSend, boardId, clickText, closeBoardSettings, openBoardSettings, page, problems, settle, shot, switchViewport, typeInto } = ctx;
  const firstListId = (await api(`/boards/${boardId}`)).lists[0].id;
  for (const title of ["Archive me", "Delete me"]) {
    await apiSend("POST", `/lists/${firstListId}/cards`, { title });
    await (await page.waitForFunction((title) => [...document.querySelectorAll(".card-front")].find((card) => card.textContent.includes(title)), {}, title)).asElement().click();
    await page.waitForSelector(".card-dialog");
    await clickText(".card-quick-actions button", "Archive");
    await page.waitForSelector(".card-dialog .archived-banner");
    if (await page.$(".card-dialog .composer-open")) problems.push("archived card dialog: still editable");
    if (title === "Archive me") await shot("05c2-archived-card");
    await page.keyboard.press("Escape");
    await page.waitForSelector(".card-dialog", { hidden: true });
  }
  await page.waitForFunction(() => document.querySelectorAll(".archive-lane .archive-lane-item:not(.archive-lane-list)").length === 2);
  await shot("05d-archive-lane-light");
  await page.evaluate(() => (document.documentElement.dataset.theme = "dark"));
  await shot("05e-archive-lane-dark");
  await page.evaluate(() => (document.documentElement.dataset.theme = "light"));

  // Restoring and deleting in the card dialog keep the lane in step without a reload.
  for (const title of ["Dialog restore", "Dialog delete"]) {
    await apiSend("POST", `/lists/${firstListId}/cards`, { title });
    await (await page.waitForFunction((title) => [...document.querySelectorAll(".card-front")].find((card) => card.textContent.includes(title)), {}, title)).asElement().click();
    await page.waitForSelector(".card-dialog");
    await clickText(".card-quick-actions button", "Archive");
    await page.waitForSelector(".card-dialog .archived-banner");
    await page.keyboard.press("Escape");
    await page.waitForSelector(".card-dialog", { hidden: true });
    await clickText(".archive-lane .archive-item-title", title);
    await page.waitForSelector(".card-dialog .archived-banner");
    if (title === "Dialog restore") {
      await clickText(".card-quick-actions button", "Restore");
      await page.waitForFunction(() => !document.querySelector(".card-dialog .archived-banner"));
    } else {
      await clickText(".card-quick-actions button", "Delete for good");
      await answerConfirm("Delete card");
      await page.waitForSelector(".card-dialog", { hidden: true });
    }
    await page.keyboard.press("Escape");
    await page.waitForFunction((title) => ![...document.querySelectorAll(".archive-lane .archive-item-title")].some((item) => item.textContent === title), {}, title);
  }
  await page.waitForFunction(() => [...document.querySelectorAll(".list-cards .card-front")].some((card) => card.textContent.includes("Dialog restore")));
  if ((await api(`/boards/${boardId}/archived?kind=cards`)).cards.length !== 2) problems.push("archive lane: restoring or deleting in the card dialog left the archive wrong");

  await page.click('.archive-lane [aria-label="Open the archive panel"]');
  await page.waitForSelector(".side-panel");
  // From the lane the panel only closes; from the board settings it also goes back to them.
  if (await page.$('.side-panel [aria-label="Back"]')) problems.push("archive panel: back arrow when opened from the lane");
  await page.keyboard.press("Escape");
  await page.waitForSelector(".side-panel", { hidden: true });
  // The corner button opens the same panel and hides while it is open.
  await page.click('.board-page [aria-label="Open the archive"]');
  await page.waitForSelector(".side-panel");
  if (await page.$('.board-page [aria-label="Open the archive"]')) problems.push("archive button: still shown with the panel open");
  await page.keyboard.press("Escape");
  await page.waitForSelector(".side-panel", { hidden: true });
  await openBoardSettings("archive");
  await clickText(".settings-page button", "Open archive");
  await page.waitForSelector('.side-panel [aria-label="Back"]');
  await page.click('.side-panel [aria-label="Back"]');
  await page.waitForSelector(".settings-page");
  await page.waitForSelector(".side-panel", { hidden: true });
  await closeBoardSettings();
  await page.locator('.archive-lane [aria-label="Open the archive panel"]').click();
  await page.waitForSelector(".side-panel");
  await typeInto(".side-panel .archive-search", "Archive");
  await page.waitForFunction(() => document.querySelectorAll(".side-panel .archive-item").length === 1);
  await shot("05f-archive-panel-light");
  await page.evaluate(() => (document.documentElement.dataset.theme = "dark"));
  await shot("05g-archive-panel-dark");
  await page.evaluate(() => (document.documentElement.dataset.theme = "light"));
  // Phones get the panel at full width. The touch viewport reloads the page, so the panel is opened again.
  await switchViewport({ width: 390, height: 780, isMobile: true, hasTouch: true });
  await page.locator('.archive-lane [aria-label="Open the archive panel"]').click(); // waits for the reloaded board's button
  await page.waitForSelector(".side-panel .archive-item");
  if ((await page.$eval(".side-panel", (panel) => panel.offsetWidth)) < 380) problems.push("archive panel: not full width on a phone");
  await settle(); // the panel slides in
  await shot("09c-archive-panel-phone");
  await switchViewport({ width: 1280, height: 800 });
  await page.locator('.archive-lane [aria-label="Open the archive panel"]').click();
  await page.waitForSelector(".side-panel");
  await typeInto(".side-panel .archive-search", "Archive");
  await page.waitForFunction(() => document.querySelectorAll(".side-panel .archive-item").length === 1);
  await clickText(".side-panel .archive-item button", "Restore");
  await page.waitForFunction(() => [...document.querySelectorAll(".list-cards .card-front")].some((card) => card.textContent.includes("Archive me")));
  await page.$eval(".side-panel .archive-search", (input) => (input.value = ""));
  await page.type(".side-panel .archive-search", "Delete");
  await page.waitForFunction(() => document.querySelectorAll(".side-panel .archive-item").length === 1);
  await clickText(".side-panel .archive-item button", "Delete for good");
  await answerConfirm("Delete card");
  await page.waitForFunction(() => document.querySelectorAll(".side-panel .archive-item").length === 0);
  if ((await api(`/boards/${boardId}/archived?kind=cards`)).cards.length !== 0) problems.push("archive panel: the card was not deleted for good");
  await page.click('.side-panel [role="tab"]:not([aria-selected="true"])');
  await page.waitForFunction(() => document.querySelector(".side-panel .archive-item") === null);
  await page.keyboard.press("Escape");
  await page.waitForSelector(".side-panel", { hidden: true });
  Object.assign(ctx, { firstListId });
});

export const activityPanel = defineStep("activity-panel", "activity panel: shows the changes made, follows new ones live", ["archive-lane-and-panel"], async (ctx) => {
  const { apiSend, clickText, closeBoardSettings, firstListId, openBoardSettings, page, shot } = ctx;
  await openBoardSettings("activity");
  await clickText(".settings-page button", "Open activity");
  await page.waitForSelector(".side-panel .archive-item");
  await page.waitForFunction(() => [...document.querySelectorAll(".side-panel .archive-item")].some((item) => item.textContent.includes("moved") || item.textContent.includes("added a card")));
  await clickText(".side-panel .archive-item-title", "Archive me");
  await page.waitForSelector(".card-dialog");
  await page.keyboard.press("Escape");
  await page.waitForSelector(".card-dialog", { hidden: true });
  await apiSend("POST", `/lists/${firstListId}/cards`, { title: "Live activity" });
  await page.waitForFunction(() => [...document.querySelectorAll(".side-panel .archive-item-title")].some((title) => title.textContent === "Live activity"));
  await shot("05f2-activity-panel");
  await page.keyboard.press("Escape");
  await page.waitForSelector(".side-panel", { hidden: true });

  // Back to a board without the lane for the steps that follow.
  await openBoardSettings("archive");
  await clickText(".settings-page .switch-row", "Show archive lane");
  await closeBoardSettings();
  await page.waitForSelector(".archive-lane", { hidden: true });
});

export const deleteBoardConfirm = defineStep("delete-board-confirm", "delete board confirm: needs the title, Escape cancels, light, dark and phone", ["card-front"], async (ctx) => {
  const { api, clickText, closeBoardSettings, openBoardSettings, page, problems, shot } = ctx;
  await openBoardSettings("danger");
  await clickText(".settings-page button", "Delete board");
  await page.waitForSelector(".confirm-dialog");
  if (!(await page.$eval(".confirm-dialog .danger-solid", (button) => button.disabled))) problems.push("delete board: the button is enabled before the title is typed");
  await shot("05r-delete-board-confirm-light");
  await page.evaluate(() => (document.documentElement.dataset.theme = "dark"));
  await shot("08h-delete-board-confirm-dark");
  await page.evaluate(() => (document.documentElement.dataset.theme = "light"));
  await page.type(".confirm-dialog input", "Sprint board");
  if (await page.$eval(".confirm-dialog .danger-solid", (button) => button.disabled)) problems.push("delete board: the button stays disabled after typing the title");
  await page.keyboard.press("Escape");
  await page.waitForSelector(".confirm-dialog", { hidden: true });
  if (!(await page.$(".settings-page"))) problems.push("Escape on the confirm dialog also closed the settings");
  await clickText(".settings-page button", "Delete board");
  await page.type(".confirm-dialog input", "Sprint board");
  await page.keyboard.press("Tab");
  await page.keyboard.press("Enter");
  await page.waitForSelector(".confirm-dialog", { hidden: true });
  if ((await api(`/boards/${await boardIdOfPage(page, api)}`)).board?.title !== "Sprint board") problems.push("Enter on Cancel deleted the board");
  await closeBoardSettings();
});

export const deleteThrowawayBoard = defineStep("delete-throwaway-board", "delete a throwaway board with the typed title and Enter", ["card-front"], async (ctx) => {
  const { api, apiSend, clickText, closeBoardSettings, openBoardSettings, page, problems, shot } = ctx;
  const sprintUrl = page.url();
  const throwaway = await apiSend("POST", "/boards", { title: "Throwaway", visibility: "members" });
  await page.goto(`${baseUrl}/b/${throwaway.id}`);
  await openBoardSettings("danger");
  await clickText(".settings-page button", "Delete board");
  await page.type(".confirm-dialog input", "Throwaway");
  await page.keyboard.press("Enter");
  await page.waitForFunction(() => location.pathname === "/");
  const boards = await api("/boards");
  if (JSON.stringify(boards).includes(throwaway.id)) problems.push("the typed-title confirm did not delete the board");
  await page.goto(sprintUrl);
  // Switching to a touch viewport reloads the page, so the phone shot opens the settings again.
  await page.setViewport({ width: 390, height: 780, isMobile: true, hasTouch: true });
  await openBoardSettings("danger");
  await clickText(".settings-page button", "Delete board");
  await page.waitForSelector(".confirm-dialog");
  await shot("09a-delete-board-confirm-phone");
  await page.keyboard.press("Escape");
  await closeBoardSettings();
  await page.setViewport({ width: 1280, height: 800 });
});

export const secondUser = defineStep("second-user", "second user: add as viewer, check read-only view", ["card-links"], async (ctx) => {
  const { boardId, browser, closeBoardSettings, openBoardSettings, page, problems, shotsDir, unique } = ctx;
  const other = await browser.createBrowserContext();
  const otherPage = await other.newPage();
  await otherPage.setViewport({ width: 1280, height: 800 });
  otherPage.on("pageerror", (error) => problems.push(`other pageerror: ${error.message}`));
  await registerThroughForm(otherPage, { name: "Olive Observer", email: `obs-${unique}@example.com`, password: "correct horse battery" });
  await openBoardSettings("people");
  await page.type('.settings-page input[aria-label="Search people"]', `obs-${unique}`);
  // Keyboard only: the person comes first, then the role (viewer unless changed), then Add. The matches float over the page.
  await page.waitForSelector('.user-results [role="option"][aria-selected="true"]');
  if (!(await page.$eval(".user-results", (list) => getComputedStyle(list).position === "absolute"))) problems.push("add person: the matches do not float");
  await page.keyboard.press("ArrowDown"); // the only match: the highlight wraps around
  await page.keyboard.press("Enter");
  await page.waitForFunction(() => document.activeElement?.getAttribute("aria-label") === "Role to add as");
  if ((await page.$eval('select[aria-label="Role to add as"]', (select) => select.value)) !== "viewer") problems.push("add person: the role does not default to viewer");
  await page.keyboard.press("Tab");
  await page.keyboard.press("Enter");
  await page.waitForSelector('.settings-page select[aria-label="Role of Olive Observer"]');
  if ((await page.$eval('select[aria-label="Role of Olive Observer"]', (select) => select.value)) !== "viewer") problems.push("add person: the new member is not a viewer");
  await closeBoardSettings();
  await otherPage.goto(`${baseUrl}/b/${boardId}`);
  await otherPage.waitForSelector(".card-front");
  if ((await otherPage.$$(".composer-open")).length) problems.push("viewer sees composers");
  await otherPage.screenshot({ path: `${shotsDir}/05d-viewer.png` });
  Object.assign(ctx, { other, otherPage });
});

export const visibility = defineStep("visibility", "visibility: every change asks, widening needs the title, going public the password too", ["chat"], async (ctx) => {
  const { api, boardId, clickText, clickWhenStable, closeBoardSettings, expectErrorsDuring, openBoardSettings, page, problems, shot, switchViewport, waitForApi } = ctx;
  const visibilityNow = async () => (await api(`/boards/${boardId}`)).board.visibility;
  // A reload or refetch after a viewport switch can replace the header and close the popover again,
  // so the button is clicked until the popover is there.
  const chooseInHeader = async (text) => {
    for (let attempt = 1; attempt <= 3 && !(await page.$(".popover .menu-item")); attempt++) {
      // A header that is not there after 5 s fails here, naming the button, not after a locator's 30 s.
      await clickWhenStable('.board-header [title="Change visibility"]', { timeout: 5000 });
      await page.waitForSelector(".popover .menu-item", { timeout: 2000 }).catch((error) => {
        if (!(error instanceof TimeoutError)) throw error;
      });
    }
    if (!(await page.$(".popover .menu-item"))) throw new Error("the visibility menu did not open after 3 clicks");
    await clickText(".popover .menu-item", text);
    await page.waitForSelector(".confirm-dialog");
  };
  const confirmButton = ".confirm-dialog .dialog-footer button:last-of-type";
  const isConfirmDisabled = () => page.$eval(confirmButton, (button) => button.disabled);
  const finishDialog = async (label) => {
    const saved = waitForApi("PATCH", `/boards/${boardId}`);
    await clickText(".confirm-dialog button", label);
    await page.waitForSelector(".confirm-dialog", { hidden: true });
    await saved;
  };

  await chooseInHeader("Anyone with the link");
  const worldWarning = await page.$eval(".confirm-dialog", (dialog) => dialog.textContent);
  if (!worldWarning.includes("without logging in") || !worldWarning.includes("Sprint board")) problems.push(`visibility dialog text: ${worldWarning}`);
  if (!(await isConfirmDisabled())) problems.push("visibility: the button is enabled before the title and password are given");
  await page.type(".confirm-dialog input[aria-label='Board title']", "Sprint board");
  if (!(await isConfirmDisabled())) problems.push("visibility: going public is possible without the password");
  await page.type(".confirm-dialog input[type=password]", "correct horse battery");
  if (await isConfirmDisabled()) problems.push("visibility: the button stays disabled with title and password");
  await page.evaluate(() => document.querySelectorAll(".confirm-dialog input").forEach((input) => input.blur()));
  await shot("05s-visibility-confirm-light");
  await page.evaluate(() => (document.documentElement.dataset.theme = "dark"));
  await shot("08j-visibility-confirm-dark");
  await page.evaluate(() => (document.documentElement.dataset.theme = "light"));
  await page.keyboard.press("Escape");
  await page.waitForSelector(".confirm-dialog", { hidden: true });
  // Kept: nothing is sent when the dialog is cancelled, so there is no answer to wait for; this is the time a wrong request would take.
  await sleep(300);
  if ((await visibilityNow()) !== "members") problems.push("visibility: cancelling the dialog still changed the board");

  // Switching to a touch viewport reloads the page, so the phone shot opens the dialog again.
  await switchViewport({ width: 390, height: 780, isMobile: true, hasTouch: true });
  await page.waitForSelector('.board-header [title="Change visibility"]');
  await page.click('.chat-panel [aria-label="Close chat"]'); // it covers the page on phones
  await chooseInHeader("Anyone with the link");
  await shot("09c-visibility-confirm-phone");
  await page.keyboard.press("Escape");
  await switchViewport({ width: 1280, height: 800 });
  await page.waitForSelector('.board-header [title="Change visibility"]');

  await chooseInHeader("Public: everybody with an account");
  if (await page.$(".confirm-dialog input[type=password]")) problems.push("visibility: the instance dialog asks for a password");
  await page.type(".confirm-dialog input", "Sprint board");
  await finishDialog("Show to everyone on this instance");
  if ((await visibilityNow()) !== "instance") problems.push("visibility: confirming with the title did not widen the board to the instance");

  await chooseInHeader("Anyone with the link");
  await page.type(".confirm-dialog input[aria-label='Board title']", "Sprint board");
  await page.type(".confirm-dialog input[type=password]", "not my password");
  await expectErrorsDuring(/403/, async () => {
    await page.click(confirmButton);
    await page.waitForSelector(".confirm-dialog .form-error");
  });
  if ((await visibilityNow()) !== "instance") problems.push("visibility: a wrong password changed the board");
  await page.$eval(".confirm-dialog input[type=password]", (input) => input.select());
  await page.type(".confirm-dialog input[type=password]", "correct horse battery");
  await finishDialog("Make public");
  if ((await visibilityNow()) !== "world") problems.push("visibility: title and password did not make the board public");

  await chooseInHeader("People and teams");
  if (await page.$(".confirm-dialog input")) problems.push("visibility: narrowing asks for typing");
  if (!(await page.$eval(".confirm-dialog", (dialog) => dialog.textContent.includes("no longer see")))) problems.push("visibility: narrowing does not say who loses access");
  await finishDialog("Limit to members");
  if ((await visibilityNow()) !== "members") problems.push("visibility: confirming the narrowing did not change the board");

  await openBoardSettings("owner");
  await page.select(".settings-page select", "instance"); // the first select of the page is the visibility
  await page.waitForSelector(".confirm-dialog");
  await page.keyboard.press("Escape");
  await page.waitForSelector(".confirm-dialog", { hidden: true });
  if ((await page.$eval(".settings-page select", (select) => select.value)) !== "members" || !(await page.$(".settings-page"))) {
    problems.push("visibility: Escape on the confirm dialog did not leave the settings select on the old value");
  }
  await page.select(".settings-page select", "world");
  await page.waitForSelector(".confirm-dialog");
  await page.type(".confirm-dialog input[aria-label='Board title']", "Sprint board");
  await page.type(".confirm-dialog input[type=password]", "correct horse battery");
  await finishDialog("Make public");
  if ((await visibilityNow()) !== "world") problems.push("visibility: confirming from the settings did not make the board public");
  await closeBoardSettings();
});

export const worldBoard = defineStep("world-board", "world board while logged out", ["visibility"], async (ctx) => {
  const { api, boardId, browser, expectErrorsDuring, problems, settle, shotsDir, switchViewport } = ctx;
  const anonymous = await browser.createBrowserContext();
  const anonymousPage = await anonymous.newPage();
  await anonymousPage.setViewport({ width: 1280, height: 800 });
  await anonymousPage.goto(`${baseUrl}/b/${boardId}`);
  await anonymousPage.waitForSelector(".card-front");
  // The visitor is told to log in once the page knows nobody is.
  await anonymousPage.waitForSelector(".topbar a.button", { timeout: 5000 }).catch(() => {}); // the check below reports it
  const loginLink = await anonymousPage.$(".topbar a.button");
  if (!loginLink) problems.push("logged-out visitor does not get a Log in button");
  if ((await anonymousPage.$$(".composer-open")).length) problems.push("logged-out visitor sees composers");
  if (!(await anonymousPage.content()).includes("You can read this board but not change it")) problems.push("logged-out visitor gets no read-only notice");
  if ((await anonymousPage.$$('[aria-label="Board menu"], [aria-label="Star board"]')).length) problems.push("logged-out visitor sees the board menu or the star");
  // Readers have no board settings: the address leads back to the board.
  await anonymousPage.goto(`${baseUrl}/b/${boardId}/settings/owner`);
  await anonymousPage.waitForFunction((boardId) => location.pathname === `/b/${boardId}`, {}, boardId);
  await anonymousPage.screenshot({ path: `${shotsDir}/05e-world-light.png` });
  await anonymousPage.click(".card-front");
  await anonymousPage.waitForSelector(".card-dialog");
  // A visitor has no role: the addresses keep the ids, and the slug (a members-only lookup) does not open.
  if (!new URL(anonymousPage.url()).pathname.startsWith(`/b/${boardId}/c/`)) problems.push(`a visitor's card address is not the id form: ${anonymousPage.url()}`);
  const { slug } = (await api(`/boards/${boardId}`)).board;
  await expectErrorsDuring(/404|401/, async () => {
    await anonymousPage.goto(`${baseUrl}/b/${slug}`);
    await anonymousPage.waitForFunction(() => document.querySelector(".page-message")?.textContent.includes("was not found"));
  });
  await anonymousPage.goto(`${baseUrl}/b/${boardId}`);
  await anonymousPage.click(".card-front");
  await anonymousPage.waitForSelector(".card-dialog");
  if ((await anonymousPage.$$(".card-dialog .composer-open, .card-dialog textarea")).length) problems.push("logged-out visitor can edit a card");
  await anonymousPage.screenshot({ path: `${shotsDir}/05e-world-card-light.png` });
  await anonymousPage.keyboard.press("Escape");
  await anonymousPage.emulateMediaFeatures([{ name: "prefers-color-scheme", value: "dark" }]);
  await settle(anonymousPage);
  await anonymousPage.screenshot({ path: `${shotsDir}/05e-world-dark.png` });
  await switchViewport({ width: 390, height: 780, isMobile: true, hasTouch: true }, anonymousPage);
  await anonymousPage.waitForSelector(".card-front");
  await settle(anonymousPage);
  await anonymousPage.screenshot({ path: `${shotsDir}/05e-world-phone-dark.png` });
  await anonymous.close();
});

export const boardOwnership = defineStep("board-ownership", "board ownership: a viewer reads, an editor shares the owner's rights but not the owner-only settings", ["visibility"], async (ctx) => {
  const { apiSend, boardId, browser, closeBoardSettings, goToBoardSettingsPage, openBoardSettings, page, problems, settle, shot, shotsDir, switchViewport, unique } = ctx;
  const newMember = async (name, role) => {
    const context = await browser.createBrowserContext();
    const memberPage = await context.newPage();
    await memberPage.setViewport({ width: 1280, height: 800 });
    memberPage.on("pageerror", (error) => problems.push(`${name} pageerror: ${error.message}`));
    await memberPage.goto(`${baseUrl}/register`);
    await memberPage.waitForSelector('input[autocomplete="name"]');
    await memberPage.type('input[autocomplete="name"]', name);
    await memberPage.type('input[type="email"]', `${role}-${unique}@example.com`);
    await memberPage.type('input[type="password"]', "correct horse battery");
    await memberPage.click("button.primary");
    await memberPage.waitForSelector(".topbar .avatar");
    await apiSend("POST", `/boards/${boardId}/members`, { email: `${role}-${unique}@example.com`, role });
    await memberPage.goto(`${baseUrl}/b/${boardId}`);
    await memberPage.waitForSelector(".board-page");
    return { context, memberPage };
  };
  const openSettings = async (target) => {
    await target.waitForSelector('[aria-label="Board menu"]');
    await target.click('[aria-label="Board menu"]');
    await target.waitForSelector(".settings-page");
  };
  // The owner-only controls sit on three pages; the last one visited is the owner page, which the shots show.
  const ownerOnlyState = async (target) => {
    await goToBoardSettingsPage("danger", target);
    const deleteDisabled = await target.evaluate(() => [...document.querySelectorAll(".settings-page button")].find((el) => el.textContent.includes("Delete board"))?.disabled);
    await goToBoardSettingsPage("people", target);
    const hasAddPerson = await target.evaluate(() => Boolean(document.querySelector('.settings-page input[aria-label="Search people"]')));
    await goToBoardSettingsPage("owner", target);
    return target.evaluate((rest) => {
      const visibility = [...document.querySelectorAll(".settings-page label")].find((label) => label.textContent.includes("Visibility"))?.querySelector("select");
      const button = (text) => [...document.querySelectorAll(".settings-page button")].find((el) => el.textContent.includes(text));
      return {
        ...rest,
        visibilityDisabled: visibility?.disabled,
        transferDisabled: button("Transfer ownership")?.disabled,
        note: document.querySelector(".settings-page")?.textContent.includes("Only the board owner can change this"),
      };
    }, { deleteDisabled, hasAddPerson });
  };

  const viewer = await newMember("Vera Viewer", "viewer");
  if ((await viewer.memberPage.$$(".composer-open, .add-list")).length) problems.push("a viewer sees composers");
  await shot("05f-owner-board-light");
  await viewer.memberPage.screenshot({ path: `${shotsDir}/05f-viewer-board-light.png` });
  await openSettings(viewer.memberPage);
  const viewerState = await ownerOnlyState(viewer.memberPage);
  if (!viewerState.visibilityDisabled || !viewerState.transferDisabled || !viewerState.note || viewerState.hasAddPerson) problems.push(`viewer's board settings: ${JSON.stringify(viewerState)}`);
  await viewer.memberPage.screenshot({ path: `${shotsDir}/05f-viewer-settings-light.png` });
  await viewer.memberPage.emulateMediaFeatures([{ name: "prefers-color-scheme", value: "dark" }]);
  await settle(viewer.memberPage);
  await viewer.memberPage.screenshot({ path: `${shotsDir}/05f-viewer-settings-dark.png` });
  await switchViewport({ width: 390, height: 780, isMobile: true, hasTouch: true }, viewer.memberPage);
  await viewer.memberPage.waitForSelector(".settings-page");
  await settle(viewer.memberPage);
  await viewer.memberPage.screenshot({ path: `${shotsDir}/05f-viewer-settings-phone-dark.png` });
  await viewer.context.close();

  const editor = await newMember("Eddie Editor", "editor");
  await openSettings(editor.memberPage);
  const editorState = await ownerOnlyState(editor.memberPage);
  if (!editorState.visibilityDisabled || !editorState.transferDisabled || !editorState.deleteDisabled || !editorState.note || !editorState.hasAddPerson) {
    problems.push(`editor's board settings: ${JSON.stringify(editorState)}`);
  }
  await editor.memberPage.screenshot({ path: `${shotsDir}/05g-editor-settings-light.png` });
  await editor.memberPage.emulateMediaFeatures([{ name: "prefers-color-scheme", value: "dark" }]);
  await settle(editor.memberPage);
  await editor.memberPage.screenshot({ path: `${shotsDir}/05g-editor-settings-dark.png` });
  await switchViewport({ width: 390, height: 780, isMobile: true, hasTouch: true }, editor.memberPage);
  await editor.memberPage.waitForSelector(".settings-page");
  await settle(editor.memberPage);
  await editor.memberPage.screenshot({ path: `${shotsDir}/05g-editor-settings-phone-dark.png` });
  await editor.context.close();

  await openBoardSettings("owner");
  const ownerState = await ownerOnlyState(page);
  if (ownerState.visibilityDisabled || ownerState.transferDisabled || ownerState.deleteDisabled || ownerState.note) problems.push(`owner's board settings: ${JSON.stringify(ownerState)}`);
  await shot("05h-owner-settings-light");
  await closeBoardSettings();
  // The board menu opens the first page this role has, and a close button leads back to the board.
  await page.click('[aria-label="Board menu"]');
  await page.waitForFunction(() => location.pathname.endsWith("/settings/background"));
  await closeBoardSettings();
});

export const boardLayout = defineStep("board-layout", "board layout: slim header, members popover, long words stay inside the card", ["board-ownership"], async (ctx) => {
  const { api, apiSend, boardId, clickText, closeBoardSettings, closeChat, page, problems, settle, shot, switchViewport } = ctx;
  const layoutLists = (await api(`/boards/${boardId}`)).lists;
  await apiSend("POST", `/lists/${layoutLists[0].id}/cards`, { title: `Unbroken${"x".repeat(80)}` });
  await page.reload();
  await page.waitForSelector(".board-members .avatar");
  if (await page.$(".chat-panel:not([hidden])")) await closeChat(page);
  const overflowing = await page.$$eval(".card-front", (cards) => cards.filter((card) => card.scrollWidth > card.clientWidth).length);
  if (overflowing) problems.push(`board layout: ${overflowing} card fronts overflow horizontally`);
  await page.waitForSelector(".list-count", { timeout: 5000 }).catch(() => problems.push("board layout: lists show no card count"));
  await shot("16-board-layout-light");
  await page.click(".board-members-button");
  await page.waitForSelector(".members-popover");
  if (!(await page.$$eval(".members-popover .member-row", (rows) => rows.length >= 3))) problems.push("board layout: the members popover misses the members");
  await shot("16-board-members-popover-light");
  await clickText(".members-popover button", "Manage members");
  await page.waitForFunction(() => location.pathname.endsWith("/settings/people"));
  await closeBoardSettings();
  await page.emulateMediaFeatures([{ name: "prefers-color-scheme", value: "dark" }]);
  await settle();
  await shot("16-board-layout-dark");
  await page.click(".board-members-button");
  await page.waitForSelector(".members-popover");
  await shot("16-board-members-popover-dark");
  await page.keyboard.press("Escape");
  await switchViewport({ width: 390, height: 780, isMobile: true, hasTouch: true });
  await page.waitForSelector(".board-header");
  await settle();
  const headerHeight = await page.$eval(".board-header", (el) => el.getBoundingClientRect().height);
  if (headerHeight > 56) problems.push(`board layout: the header wraps on a phone (${headerHeight}px high)`);
  if (await page.$eval(".board-members", (el) => getComputedStyle(el).display !== "none")) problems.push("board layout: the member row shows next to the profile button on a phone");
  await shot("16-board-layout-phone-dark");
  await page.emulateMediaFeatures([{ name: "prefers-color-scheme", value: "light" }]);
  await page.setViewport({ width: 1280, height: 800 });
});

export const templates = defineStep("templates", "templates: mark a board, create a board from it, add a card from a template card", ["card-front"], async (ctx) => {
  const { apiSend, clickText, closeBoardSettings, openBoardSettings, page, problems, shot } = ctx;
  const kit = await apiSend("POST", "/boards", { title: "Retro kit" });
  const kitList = await apiSend("POST", `/boards/${kit.id}/lists`, { title: "Ideas" });
  const kitCard = await apiSend("POST", `/lists/${kitList.id}/cards`, { title: "Retro notes" });
  await apiSend("PATCH", `/cards/${kitCard.id}`, { description: "What went well?", is_template: true });
  await page.goto(`${baseUrl}/b/${kit.id}`);
  await page.waitForSelector(".board-page");
  await openBoardSettings("owner");
  await clickText(".settings-page .switch-row", "Use as a template");
  await closeBoardSettings();
  await page.waitForFunction(() => document.querySelector(".board-template-badge"));
  await page.goto(`${baseUrl}/`);
  await page.waitForSelector(".home-section .tile");
  const templateTiles = await page.$$eval(".home-section", (sections) =>
    sections.filter((section) => section.querySelector("h2")?.textContent === "Templates").flatMap((section) => [...section.querySelectorAll(".tile-title")].map((tile) => tile.textContent)),
  );
  if (templateTiles.length !== 1 || !templateTiles[0].includes("Retro kit")) problems.push(`templates: the Templates section lists ${JSON.stringify(templateTiles)}`);
  await clickText(".tile-create", "Create new board");
  await page.waitForSelector(`.dialog option[value="${kit.id}"]`);
  await page.select(".dialog select", kit.id);
  await shot("05k-template-picker");
  await page.click(".dialog button.primary");
  await page.waitForFunction((kitId) => location.pathname.startsWith("/b/") && !location.pathname.includes(kitId), {}, kit.id);
  await page.waitForSelector(".card-front");
  const copiedCards = await page.$$eval(".card-front .card-title", (titles) => titles.map((title) => title.textContent));
  if (copiedCards.length !== 1 || copiedCards[0] !== "Retro notes") problems.push(`templates: the copy has the cards ${JSON.stringify(copiedCards)}`);
  await clickText(".list-footer button", "From template…");
  await clickText(".popover .menu-item", "Retro notes");
  await page.waitForFunction(() => document.querySelectorAll(".card-front").length === 2);
});

export const boardCovers = defineStep("board-covers", "board settings: hiding the card covers removes them from the card front, showing them brings them back", ["card-front"], async (ctx) => {
  const { clickText, closeBoardSettings, openBoardSettings, page } = ctx;
  await openBoardSettings("background");
  await clickText(".settings-page .switch-row", "Show card covers");
  await closeBoardSettings();
  await page.waitForFunction(() => document.querySelector(".card-front .card-cover-image") === null);
  await openBoardSettings("background");
  await clickText(".settings-page .switch-row", "Show card covers");
  await closeBoardSettings();
  await page.waitForSelector(".card-front .card-cover-image");
});
