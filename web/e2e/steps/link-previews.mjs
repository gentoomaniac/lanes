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
  Object.assign(ctx, { previewSite, showLinkPreviews });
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
