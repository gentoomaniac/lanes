// Steps of the Trello import.
import { baseUrl } from "../lib.mjs";
import { defineStep } from "../runner.mjs";

export const importPageLight = defineStep("import-page-light", "import page in light", ["register"], async (ctx) => {
  const { mapFirstTrelloMemberToErin, openTrelloImport, shot } = ctx;
  await openTrelloImport();
  await mapFirstTrelloMemberToErin();
  await shot("06a-import-trello-light");
});

export const accountImportLight = defineStep("account-import-light", "account import in light", ["card-links"], async (ctx) => {
  const { boardId, page, trelloAccountScreens } = ctx;
  await trelloAccountScreens("light", { width: 1280, height: 1500 });
  await page.goto(`${baseUrl}/b/${boardId}`);
  await page.waitForSelector(".card-front");
});

export const accountImportDarkPhone = defineStep("account-import-dark-phone", "account import in dark and on a phone", ["chat", "card-links"], async (ctx) => {
  const { boardId, cardFrontWithTitle, clickText, openChat, page, shot, trelloAccountScreens } = ctx;
  await trelloAccountScreens("dark", { width: 1280, height: 1500 });
  await trelloAccountScreens("phone", { width: 390, height: 2000, isMobile: true, hasTouch: true });

  await page.goto(`${baseUrl}/b/${boardId}`);
  await page.waitForSelector(".card-front");
  await page.click(".card-front");
  await page.waitForSelector(".card-dialog");
  await shot("07-card-dark");
  await page.keyboard.press("Escape");
  await shot("08-board-dark");
  await openChat(page);
  await shot("08a-chat-dark");
  await page.keyboard.press("f");
  await page.waitForSelector(".filter-panel");
  await page.waitForFunction(() => document.activeElement?.matches(".filter-panel input"));
  await page.keyboard.type("ship");
  await page.waitForSelector(".filter-status");
  await shot("08b-filter-dark");
  await page.keyboard.press("Escape");
  await clickText(".filter-status button", "Clear");
  await page.waitForSelector(".filter-status", { hidden: true });
  await (await cardFrontWithTitle("Ship it")).click();
  await page.waitForSelector(".card-links");
  await shot("08c-card-links-dark");
  await page.keyboard.press("Escape");
});

export const importTrelloBoard = defineStep("import-trello-board", "import a Trello board", ["register"], async (ctx) => {
  const { clickText, mapFirstTrelloMemberToErin, openTrelloImport, page, problems, shot } = ctx;
  await openTrelloImport();
  await mapFirstTrelloMemberToErin();
  await shot("08c-import-trello-mapped-dark");
  await clickText(".import-target button", "Import board");
  // The export has notes (unsupported attachments), so the page lists them before the board opens.
  await page.waitForSelector(".import-page .import-warnings");
  await clickText(".import-page a", "Website Relaunch");
  await page.waitForFunction(() => document.querySelectorAll(".board-page .list").length === 3);
  const importedLists = await page.$$eval(".list", (lists) => lists.map((list) => list.getAttribute("aria-label")));
  if (importedLists.join() !== "Backlog,Doing,Done") problems.push(`imported lists: ${importedLists}`);
  const importedTitles = await page.$$eval(".card-title", (titles) => titles.map((title) => title.textContent));
  if (!importedTitles.includes("Write launch plan") || importedTitles.length !== 3) problems.push(`imported cards: ${importedTitles}`);
  const importedLabels = await page.$$eval(".label-chip", (chips) => chips.length);
  if (importedLabels < 3) problems.push(`imported labels on cards: ${importedLabels}`);
  await shot("08d-imported-board-dark");
  await clickText(".card-front", "Write launch plan");
  await page.waitForSelector(".card-dialog .comment");
  const importedChecklists = await page.$$eval(".checklist", (lists) => lists.length);
  const importedComments = await page.$$eval(".comment", (comments) => comments.map((comment) => comment.textContent));
  if (importedChecklists !== 2) problems.push(`imported checklists: ${importedChecklists}`);
  if (importedComments.length !== 2 || !importedComments.some((text) => text.includes("Originally by Carol Unmapped"))) problems.push(`imported comments: ${importedComments}`);
  await shot("08e-imported-card-dark");
  await page.keyboard.press("Escape");
  await page.waitForSelector(".card-dialog", { hidden: true });
});
