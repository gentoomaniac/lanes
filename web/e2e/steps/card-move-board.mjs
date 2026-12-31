// A card moves to another board: the dialog says what changes, the card gets the number of the
// new board, its old reference still opens it, and a member of the old board only is told that it
// left, never where it went. Moving it back gives the old number again.
import { baseUrl, watchPage } from "../lib.mjs";
import { defineStep } from "../runner.mjs";

export const cardMoveBoard = defineStep(
  "card-move-board",
  "moving a card to another board: the dialog, the new reference, the old address, a member of the old board only, back again",
  ["second-user"],
  async (ctx) => {
    const { apiSend, boardId, clickText, other, otherPage, page, problems, settle, shot, unique } = ctx;
    const check = (condition, what) => condition || problems.push(`card move board: ${what}`);
    const waitForPath = (path) => page.waitForFunction((expected) => location.pathname === expected, {}, path);
    await page.setViewport({ width: 1280, height: 800 });

    const source = await apiSend("POST", "/boards", { title: `Move Source ${unique}` });
    const target = await apiSend("POST", "/boards", { title: `Move Target ${unique}` });
    const sourceList = await apiSend("POST", `/boards/${source.id}/lists`, { title: "To do" });
    const targetList = await apiSend("POST", `/boards/${target.id}/lists`, { title: "Inbox" });
    await apiSend("POST", `/lists/${targetList.id}/cards`, { title: "Already there" });
    const staying = await apiSend("POST", `/lists/${sourceList.id}/cards`, { title: "Stays" });
    const moving = await apiSend("POST", `/lists/${sourceList.id}/cards`, { title: "Travels" });
    const oldRef = moving.ref;
    check(oldRef === `${source.slug}-2` && staying.number === 1, `the card is ${oldRef}`);

    // The second user of the run is a member of the old board only, in a tab of their own. (A new
    // account would count against the sign-ups an address may make in an hour.)
    const olive = await otherPage.evaluate(async () => (await fetch("/api/me")).json());
    await apiSend("POST", `/boards/${source.id}/members`, { user_id: olive.id, role: "editor" });
    const bobPage = await other.newPage();
    await bobPage.setViewport({ width: 1280, height: 800 });
    watchPage(bobPage, problems, { label: "card move board: member of the old board", isExpected: (text) => text.includes("404") || text.includes("401") });
    await bobPage.goto(`${baseUrl}/b/${source.slug}`);
    await bobPage.waitForFunction(() => document.querySelectorAll(".card-front").length === 2);

    // The dialog names what changes, and the move lands on the new board with its number.
    await page.goto(`${baseUrl}/b/${source.slug}/2`);
    await page.waitForSelector(".card-dialog");
    await clickText(".card-dialog .button", "Move to board…");
    await page.waitForSelector(".move-board-list");
    await page.type('input[type="search"]', `Move Target ${unique}`);
    await clickText(".move-board-list .menu-item", `Move Target ${unique}`);
    await page.waitForFunction((ref) => document.body.textContent.includes(`${ref} keeps opening the card`), {}, oldRef);
    await shot("move-board-dialog-light");
    await clickText(".dialog-footer .button.danger", `Move to Move Target ${unique}`);
    await waitForPath(`/b/${target.slug}/2`);
    await page.waitForSelector(".card-dialog");
    const newRef = `${target.slug}-2`;
    check((await page.$eval(".card-location .card-ref", (element) => element.textContent)) === newRef, `the dialog shows ${newRef}`);
    await page.waitForFunction((ref) => [...document.querySelectorAll(".card-dialog .activity-entry")].some((entry) => entry.textContent.includes(`from ${ref}`)), {}, oldRef);
    await shot("move-board-history-light");

    // The old address and the short form open the card on its new board.
    await page.goto(`${baseUrl}/b/${source.slug}/2`);
    await waitForPath(`/b/${target.slug}/2`);
    await page.goto(`${baseUrl}/${oldRef.toLowerCase()}`);
    await waitForPath(`/b/${target.slug}/2`);
    await page.waitForSelector(".card-dialog");

    // The member of the old board only sees the card go without a reload, and the old address is not found.
    await bobPage.waitForFunction(() => document.querySelectorAll(".card-front").length === 1);
    const bobAnswer = async (path) => bobPage.evaluate(async (url) => (await fetch(url)).status, path);
    check((await bobAnswer(`/api/refs/${oldRef}`)) === 404, "the old reference answers a member of the old board only with 404");
    await ctx.expectErrorsDuring(/404/, async () => {
      await bobPage.goto(`${baseUrl}/b/${source.slug}/2`);
      await bobPage.waitForFunction(() => document.querySelector(".page-message")?.textContent.includes("was not found"));
    });
    const feedText = await bobPage.evaluate(async (id) => JSON.stringify(await (await fetch(`/api/boards/${id}/activity`)).json()), source.id);
    check(!feedText.includes(target.id) && !feedText.includes(`Move Target ${unique}`), "the feed of the old board names the new one");
    check(feedText.includes("card_left_board"), "the feed of the old board does not say that the card left");
    await bobPage.close();

    // Back again: the old number returns.
    await clickText(".card-dialog .button", "Move to board…");
    await page.type('input[type="search"]', `Move Source ${unique}`);
    await clickText(".move-board-list .menu-item", `Move Source ${unique}`);
    await page.waitForFunction(() => document.querySelector(".dialog-footer .button.danger")?.textContent.includes("Move to Move Source"));
    await clickText(".dialog-footer .button.danger", `Move to Move Source ${unique}`);
    await waitForPath(`/b/${source.slug}/2`);
    await page.waitForSelector(".card-dialog");
    check((await page.$eval(".card-location .card-ref", (element) => element.textContent)) === oldRef, `the card is ${oldRef} again`);
    await settle();

    // The later steps expect the board of the run, and no more boards than it made.
    await apiSend("DELETE", `/boards/${source.id}`);
    await apiSend("DELETE", `/boards/${target.id}`);
    await page.goto(boardId ? `${baseUrl}/b/${boardId}` : baseUrl);
    await page.waitForSelector(boardId ? ".board-header" : ".topbar");
  },
  { expects: [/404/] },
);
