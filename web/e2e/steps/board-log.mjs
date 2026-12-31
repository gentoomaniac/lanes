// The board log in the board settings: what the owner did to lists, people, labels and cards is
// in it, newest first, with the titles of what was deleted; the groups filter it and the address
// keeps the filter; more than a page is read with "Show older"; and who may see it follows the
// activity switches, with readers who are not members never seeing it.
import { baseUrl } from "../lib.mjs";
import { defineStep } from "../runner.mjs";

export const boardLog = defineStep(
  "board-log",
  "board log: the entries newest first with snapshot titles, the group filters and the address, Show older, who sees the Log page",
  ["second-user"],
  async (ctx) => {
    const { apiSend, boardId, clickText, otherPage, page, problems, settle, shot, unique } = ctx;
    const check = (condition, what) => condition || problems.push(`board log: ${what}`);
    await page.setViewport({ width: 1280, height: 800 });

    const board = await apiSend("POST", "/boards", { title: `Log ${unique}` });
    const olive = await otherPage.evaluate(async () => (await fetch("/api/me")).json());

    // What the owner does: lists (renamed, archived, moved, deleted), a member (added, changed, removed), a label, a card.
    const toDo = await apiSend("POST", `/boards/${board.id}/lists`, { title: "To do" });
    await apiSend("PATCH", `/lists/${toDo.id}`, { title: "Backlog" });
    await apiSend("PATCH", `/lists/${toDo.id}`, { archived: true });
    await apiSend("PATCH", `/lists/${toDo.id}`, { archived: false });
    const doing = await apiSend("POST", `/boards/${board.id}/lists`, { title: "Doing" });
    await apiSend("POST", `/lists/${doing.id}/move`, { index: 0 });
    await apiSend("PATCH", `/lists/${doing.id}`, { archived: true });
    await apiSend("DELETE", `/lists/${doing.id}`);
    await apiSend("POST", `/boards/${board.id}/members`, { user_id: olive.id, role: "editor" });
    await apiSend("PATCH", `/boards/${board.id}/members/${olive.id}`, { role: "viewer" });
    await apiSend("DELETE", `/boards/${board.id}/members/${olive.id}`);
    const label = await apiSend("POST", `/boards/${board.id}/labels`, { name: "Bug", color: "red" });
    await apiSend("PATCH", `/labels/${label.id}`, { color: "blue" });
    await apiSend("DELETE", `/labels/${label.id}`);
    const card = await apiSend("POST", `/lists/${toDo.id}/cards`, { title: "Disposable" });
    await apiSend("PATCH", `/cards/${card.id}`, { archived: true });
    await apiSend("DELETE", `/cards/${card.id}`);

    const entries = () => page.$$eval(".settings-page .archive-item-main", (items) => items.map((item) => item.textContent));
    await page.goto(`${baseUrl}/b/${board.slug}/settings/log`);
    await page.waitForSelector(".settings-page .archive-item");
    const text = (await entries()).join("\n");
    for (const phrase of [
      'added the list "To do"',
      'renamed the list "To do" to "Backlog"',
      'archived the list "Backlog"',
      'restored the list "Backlog"',
      'moved the list "Doing" to the first place',
      'deleted the empty list "Doing"',
      "added Olive Observer to the board as editor",
      "changed the role of Olive Observer from editor to viewer",
      "removed Olive Observer from the board",
      'created the label "Bug"',
      'changed the color of the label "Bug" from red to blue',
      'deleted the label "Bug"',
      'deleted the card "Disposable"',
    ]) {
      check(text.includes(phrase), `the log lacks "${phrase}"`);
    }
    check(text.indexOf('deleted the card "Disposable"') < text.indexOf('added the list "To do"'), "the newest entry is not first");
    await shot("board-log-light");

    // The groups: hiding all but one leaves its entries, and the address keeps the choice.
    for (const group of ["People", "Cards", "Board", "Labels", "Automation"]) await clickText(".settings-page button[aria-pressed]", group);
    await page.waitForFunction(() => location.search === "?type=lists");
    await page.waitForFunction(() => {
      const items = [...document.querySelectorAll(".settings-page .archive-item-main")];
      return items.length > 0 && !items.some((item) => item.textContent.includes("Bug"));
    });
    const lists = (await entries()).join("\n");
    check(lists.includes('deleted the empty list "Doing"') && !lists.includes("label") && !lists.includes("Disposable"), "the Lists filter shows other entries");
    await page.goto(`${baseUrl}/b/${board.slug}/settings/log?type=people`);
    await page.waitForSelector(".settings-page .archive-item");
    const people = (await entries()).join("\n");
    check(people.includes("Olive Observer") && !people.includes("list"), "the People filter after a reload shows other entries");
    check((await page.$$eval(".settings-page button[aria-pressed=true]", (buttons) => buttons.map((button) => button.textContent))).join() === "People", "the buttons do not show the filter of the address");

    // More than a page: Show older reads the rest.
    for (let n = 1; n <= 52; n++) await apiSend("POST", `/boards/${board.id}/labels`, { name: `Label ${n}`, color: "green" });
    await page.goto(`${baseUrl}/b/${board.slug}/settings/log`);
    await page.waitForFunction(() => document.querySelectorAll(".settings-page .archive-item").length === 50);
    await clickText(".settings-page button", "Show older");
    await page.waitForFunction(() => document.querySelectorAll(".settings-page .archive-item").length > 50);
    await settle();

    // Who sees the page. Olive: an editor sees it, a viewer only when the owner switched viewers on.
    const hasLogPage = async (target, slug) => {
      await target.goto(`${baseUrl}/b/${slug}/settings`);
      await target.waitForSelector(".settings-nav a");
      return (await target.$$eval(".settings-nav a", (links) => links.map((link) => link.textContent))).includes("Log");
    };
    const logStatus = (target, boardId) => target.evaluate(async (id) => (await fetch(`/api/boards/${id}/log`)).status, boardId);
    await apiSend("POST", `/boards/${board.id}/members`, { user_id: olive.id, role: "editor" });
    check(await hasLogPage(otherPage, board.slug), "an editor does not see the Log page");
    await apiSend("PATCH", `/boards/${board.id}/members/${olive.id}`, { role: "viewer" });
    check(!(await hasLogPage(otherPage, board.slug)), "a viewer sees the Log page while the switch is off");
    check((await logStatus(otherPage, board.id)) === 403, "the log answers a viewer the switch excludes");
    await apiSend("PATCH", `/boards/${board.id}`, { activity_visibility: { viewers: true } });
    check(await hasLogPage(otherPage, board.slug), "a viewer does not see the Log page after the switch is on");
    await otherPage.goto(`${baseUrl}/b/${board.slug}/settings/log`);
    await otherPage.waitForSelector(".settings-page .archive-item");
    await apiSend("DELETE", `/boards/${board.id}/members/${olive.id}`);

    // A reader who is not a member never gets the log, whatever the setting says.
    await apiSend("PATCH", `/boards/${board.id}`, { visibility: "instance", activity_visibility: { readers: true } });
    check((await logStatus(otherPage, board.id)) === 403, "the log answers a reader who is not a member");
    check(
      await otherPage.evaluate(async (id) => (await fetch(`/api/boards/${id}/activity`)).status === 200, board.id),
      "the activity does not show a reader the changes the owner switched on",
    );

    // The later steps expect the board of the run, and no more boards than it made. Both tabs leave
    // the board first, so that its delete is not answered with a 404 to a page that still shows it.
    await otherPage.goto(`${baseUrl}/b/${boardId}`);
    await otherPage.waitForSelector(".card-front");
    await page.goto(boardId ? `${baseUrl}/b/${boardId}` : baseUrl);
    await page.waitForSelector(boardId ? ".board-header" : ".topbar");
    await apiSend("DELETE", `/boards/${board.id}`);
  },
);
