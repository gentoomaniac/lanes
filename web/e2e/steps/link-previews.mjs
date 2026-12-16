// Steps of the link previews fetched by the server.
import { baseUrl } from "../lib.mjs";
import { defineStep } from "../runner.mjs";
import { startPreviewSite } from "../fixtures.mjs";

export const linkPreviews = defineStep("link-previews", "link previews", ["chat", "card-links"], async (ctx) => {
  const { apiSend, cardFrontWithTitle, closeChat, page, problems, shot } = ctx;
  const previewSite = await startPreviewSite();
  // Previews are fetched by the server: the browser must never contact the linked site.
  page.on("request", (request) => {
    if (request.url().startsWith(previewSite.url)) problems.push(`link previews: the browser requested ${request.url()}`);
  });
  const previewBoard = await apiSend("POST", "/boards", { title: "Link previews" });
  const previewList = await apiSend("POST", `/boards/${previewBoard.id}/lists`, { title: "Reading" });
  await apiSend("POST", `/lists/${previewList.id}/cards`, { title: `${previewSite.url}/mandarin-duck` });
  const keyboardCard = await apiSend("POST", `/lists/${previewList.id}/cards`, { title: "Keyboards to try" });
  await apiSend("PATCH", `/cards/${keyboardCard.id}`, { description: `Compare ${previewSite.url}/keyboard with the duck: ${previewSite.url}/mandarin-duck` });
  const showLinkPreviews = async (name) => {
    await page.goto(`${baseUrl}/b/${previewBoard.id}`);
    await page.waitForSelector(".card-front .link-preview.compact");
    await page.waitForFunction(() => document.querySelectorAll(".card-front .link-preview.compact").length === 2);
    await page.waitForFunction(() => [...document.querySelectorAll(".card-front .link-preview img")].every((image) => image.complete));
    if (await page.$(".chat-panel:not([hidden])")) await closeChat(page);
    await shot(`12-link-preview-board-${name}`);
    await (await cardFrontWithTitle("Keyboards to try")).click();
    await page.waitForSelector(".card-dialog .link-preview.large");
    await page.waitForFunction(() => [...document.querySelectorAll(".card-dialog .link-preview img")].every((image) => image.complete));
    await shot(`12-link-preview-card-${name}`);
    await page.keyboard.press("Escape");
  };
  await showLinkPreviews("light");
  const fronts = await page.$$eval(".card-front", (cards) => cards.map((card) => card.textContent));
  if (!fronts[0].includes("Mandarin Duck") || fronts[0].includes("http")) problems.push(`link previews: the address-only title is not replaced: ${fronts[0]}`);
  const largeLink = await (async () => {
    await (await cardFrontWithTitle("Keyboards to try")).click();
    await page.waitForSelector(".card-dialog .link-preview.large");
    return page.$$eval(".card-dialog a.link-preview", (links) => links.map((link) => [link.target, link.rel, link.href]));
  })();
  if (largeLink.length !== 2 || largeLink.some(([target, rel]) => target !== "_blank" || rel !== "noopener noreferrer")) problems.push(`link previews: links ${JSON.stringify(largeLink)}`);
  await page.keyboard.press("Escape");
  const turnedOff = await apiSend("PATCH", "/admin/settings", { link_previews_enabled: false });
  await page.goto(`${baseUrl}/b/${previewBoard.id}`);
  await page.waitForSelector(".card-front");
  if (turnedOff.link_previews_enabled !== false || (await page.$(".link-preview"))) problems.push("link previews: still shown with the setting off");
  await apiSend("PATCH", "/admin/settings", { link_previews_enabled: true });
  Object.assign(ctx, { keyboardCard, previewBoard, previewList, previewSite, showLinkPreviews });
});

export const linkPreviewsRemoval = defineStep("link-previews-removal", "removing link previews", ["link-previews"], async (ctx) => {
  const { api, apiSend, clickText, closeBoardSettings, keyboardCard, openBoardSettings, page, previewBoard, previewList, previewSite, problems, shot } = ctx;
  const setTheme = (theme) => page.evaluate((theme) => (document.documentElement.dataset.theme = theme), theme);
  const removalCard = await apiSend("POST", `/lists/${previewList.id}/cards`, { title: "Reading list" });
  await page.goto(`${baseUrl}/b/${previewBoard.id}/c/${removalCard.id}`);
  await page.waitForSelector(".card-dialog");
  await page.click(".description-placeholder");
  await page.type('.card-dialog textarea[aria-label="Description"]', `Duck ${previewSite.url}/mandarin-duck and keyboard ${previewSite.url}/keyboard`);
  await page.waitForFunction(() => document.querySelectorAll(".card-dialog .link-preview.placeholder").length === 2);
  await shot("12-link-preview-placeholders-light");
  await setTheme("dark");
  await shot("12-link-preview-placeholders-dark");
  await setTheme("light");
  // The duck's placeholder goes; saving stores that, so only the keyboard is fetched and shown.
  await page.click(".card-dialog .link-preview-frame .link-preview-remove");
  await page.waitForFunction(() => document.querySelectorAll(".card-dialog .link-preview.placeholder").length === 1);
  await clickText(".card-dialog button", "Save");
  await page.waitForSelector(".card-dialog .link-preview.large:not(.placeholder)");
  const afterSave = await api(`/cards/${removalCard.id}`);
  if (afterSave.link_previews.length !== 1 || !afterSave.link_previews[0].url.endsWith("/keyboard") || afterSave.dismissed_link_previews.length !== 1) {
    problems.push(`link previews: placeholder removal ${JSON.stringify([afterSave.link_previews, afterSave.dismissed_link_previews])}`);
  }
  if ((await page.$$(".card-dialog .link-preview.large")).length !== 1) problems.push("link previews: the removed placeholder came back as a preview");
  await shot("12-link-preview-cross-light");
  await setTheme("dark");
  await shot("12-link-preview-cross-dark");
  await setTheme("light");

  // The cross of a shown preview removes it; the other cards that show the page keep theirs.
  await page.click(".card-dialog .link-preview-frame .link-preview-remove");
  await page.waitForFunction(() => !document.querySelector(".card-dialog .link-preview.large"));
  if ((await api(`/cards/${keyboardCard.id}`)).link_previews.length !== 2) problems.push("link previews: removing one card's preview changed another card");
  await clickText(".card-dialog button", "Show previews");
  await page.waitForFunction(() => document.querySelectorAll(".card-dialog .link-preview.large").length === 2);

  // The user option hides them in the app and the board option removes them for everybody.
  await apiSend("PATCH", "/me", { show_link_previews: false });
  await page.goto(`${baseUrl}/b/${previewBoard.id}`);
  await page.waitForSelector(".card-front");
  if (await page.$(".link-preview")) problems.push("link previews: shown although the user turned them off");
  await apiSend("PATCH", "/me", { show_link_previews: true });
  await page.goto(`${baseUrl}/b/${previewBoard.id}`);
  await page.waitForSelector(".card-front .link-preview.compact");
  await openBoardSettings("link-previews");
  await clickText(".settings-page label", "Show link previews on cards");
  await page.waitForFunction(() => document.querySelector(".settings-page input[type=checkbox]")?.checked === false);
  await closeBoardSettings();
  await page.waitForFunction(() => document.querySelector(".card-front") && !document.querySelector(".card-front .link-preview"));
  if ((await api(`/cards/${keyboardCard.id}`)).link_previews.length !== 0) problems.push("link previews: the board still has previews with the board option off");
  await openBoardSettings("link-previews");
  await clickText(".settings-page label", "Show link previews on cards");
  await closeBoardSettings();
  await page.waitForSelector(".card-front .link-preview.compact");
  await apiSend("PATCH", `/cards/${removalCard.id}`, { archived: true }); // the later steps count the previews of two cards
});

export const linkPreviewsPhoneDark = defineStep("link-previews-phone-dark", "link previews on a phone and in dark", ["link-previews", "server-invite"], async (ctx) => {
  const { filterBoardsByUser, goToSettingsPage, page, previewSite, shot, showLinkPreviews } = ctx;
  await showLinkPreviews("phone");
  await page.setViewport({ width: 1280, height: 800 });
  await showLinkPreviews("dark");
  await page.setViewport({ width: 390, height: 780, isMobile: true, hasTouch: true });
  previewSite.close();
  await page.goto(`${baseUrl}/admin`);
  await page.waitForSelector(".overview-list");
  await goToSettingsPage("/admin/general");
  await page.waitForSelector(".mode-option");
  await goToSettingsPage("/admin/users");
  await page.waitForSelector(".user-row");
  await shot("11-admin-users-phone");
  await goToSettingsPage("/admin/boards");
  await page.waitForSelector(".admin-boards tbody tr");
  await filterBoardsByUser("Ines", "11c-admin-boards-picker-phone");
  await shot("11b-admin-boards-phone");
  await page.setViewport({ width: 1280, height: 800 });
});

export const linkPreviewCache = defineStep("link-preview-cache", "server settings: the link preview cache shows its size and the pictures can be deleted", ["link-previews-phone-dark"], async (ctx) => {
  const { answerConfirm, api, apiSend, clickText, page, problems } = ctx;
  await apiSend("POST", "/me/sudo", { password: "correct horse battery" }); // the password window may be over
  await page.setViewport({ width: 1280, height: 800 });
  await page.goto(`${baseUrl}/admin/general`);
  await page.waitForSelector(".link-preview-cache-size");
  await page.waitForFunction(() => /\d+ saved previews, [1-9]\d* pictures and icons/.test(document.querySelector(".link-preview-cache-size")?.textContent ?? ""));
  await clickText(".admin-section button", "Delete all preview pictures");
  await answerConfirm("Delete all preview pictures");
  await page.waitForFunction(() => /, 0 pictures and icons, 0 B/.test(document.querySelector(".link-preview-cache-size")?.textContent ?? ""));
  const cache = await api("/admin/link-previews/cache");
  if (cache.image_files !== 0 || cache.entries < 2) problems.push(`link preview cache: ${JSON.stringify(cache)}`);
  await clickText(".admin-section button", "Clear the whole preview cache");
  await answerConfirm("Clear the whole preview cache");
  await page.waitForFunction(() => /^0 saved previews/.test(document.querySelector(".link-preview-cache-size")?.textContent ?? ""));
});
