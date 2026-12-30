// Step of the personal inbox: adding a card by the quick-add field, working on it in the card
// dialog (which has no labels, members or links there, and must not call the routes that are
// closed for it: a failed request is a console error and so a problem of the run), moving it to a
// board and finding it there with a card number, and no longer in the inbox.
import { baseUrl } from "../lib.mjs";
import { defineStep } from "../runner.mjs";

export const inbox = defineStep("inbox", "personal inbox: quick-add, the card dialog, a checklist and a comment, move to a board, gone from the inbox", ["register"], async (ctx) => {
  const { api, apiSend, boardId, clickText, page, problems, settle, shot, waitForText } = ctx;
  const check = (condition, what) => condition || problems.push(`inbox: ${what}`);
  await page.emulateMediaFeatures([{ name: "prefers-color-scheme", value: "light" }]);
  await page.setViewport({ width: 1280, height: 800 });

  const board = await apiSend("POST", "/boards", { title: "Sorted cards" });
  await apiSend("POST", `/boards/${board.id}/lists`, { title: "Sorted" });
  await apiSend("POST", `/boards/${board.id}/lists`, { title: "Later" });

  // 1. Quick-add: Enter adds the card, shows it at once and keeps the field for the next one.
  await page.goto(`${baseUrl}/inbox`);
  await page.waitForSelector(".inbox-empty");
  await page.type('input[aria-label="Add to the inbox"]', "Read the design notes");
  await page.keyboard.press("Enter");
  await waitForText(".inbox-card-title", "Read the design notes");
  check((await page.evaluate(() => document.activeElement?.getAttribute("aria-label"))) === "Add to the inbox", "the field keeps the focus after an add");
  await page.waitForFunction(() => document.querySelector(".topbar-badge")?.textContent === "1");
  await shot("inbox-light");

  // 2. Open the card: the dialog has no board-only sections.
  await clickText(".inbox-card-title", "Read the design notes");
  await page.waitForSelector(".card-dialog");
  check(new URL(page.url()).pathname.startsWith("/inbox/c/"), `the card opens at ${page.url()}`);
  for (const closed of ["Members", "Labels", "Watch", "Template"]) {
    check(!(await page.$$eval(".card-quick-actions .quick-action", (buttons, name) => buttons.some((button) => button.textContent.includes(name)), closed)), `the dialog offers "${closed}"`);
  }
  check(!(await page.$(".card-links")) && !(await page.$(".card-dialog .reaction-bar")), "the dialog shows links or reactions");
  await settle();
  await shot("inbox-card-light");

  // 3. A checklist and a comment.
  await clickText(".quick-action", "Checklist");
  await page.click(".popover button.primary");
  await page.waitForSelector(".checklist");
  await page.type('.card-dialog textarea[aria-label="Write a comment"]', "Worth a card of its own");
  await page.keyboard.down("Control");
  await page.keyboard.press("Enter");
  await page.keyboard.up("Control");
  await page.waitForSelector(".comment");

  // 4. Move it to a board.
  await clickText(".card-location .button", "Move to board");
  await page.waitForSelector(".move-board-list");
  await clickText(".move-board-list .menu-item", "Sorted cards");
  await page.waitForSelector(".dialog select");
  await shot("inbox-move-light");
  await clickText(".dialog .button.danger", "Move to Sorted cards");

  // 5. It shows on the board, with a number, its checklist and comment.
  await page.waitForFunction((slug) => location.pathname.startsWith(`/b/${slug}/`), {}, board.slug);
  await page.waitForSelector(".card-dialog .card-ref");
  const ref = await page.$eval(".card-dialog .card-ref", (element) => element.textContent);
  check(/^[A-Z0-9]+-1$/.test(ref), `the card has the number 1 of the board: ${ref}`);
  await page.waitForSelector(".card-dialog .checklist");
  await page.waitForSelector(".card-dialog .comment");
  const onBoard = (await api(`/boards/${board.id}`)).cards.filter((card) => card.title === "Read the design notes");
  check(onBoard.length === 1 && onBoard[0].number === 1, `the board has the card with the number 1: ${JSON.stringify(onBoard)}`);

  // 6. It is gone from the inbox.
  await page.goto(`${baseUrl}/inbox`);
  await page.waitForSelector(".inbox-empty");
  await page.waitForFunction(() => !document.querySelector(".topbar-badge"));

  // The later steps expect the board of the run and no more boards than it made.
  await apiSend("DELETE", `/boards/${board.id}`);
  await page.goto(boardId ? `${baseUrl}/b/${boardId}` : baseUrl);
  await page.waitForSelector(boardId ? ".board-header" : ".topbar");
});
