// Steps of the table and calendar views of a board and of the workspace cards page.
import { baseUrl, sleep } from "../lib.mjs";
import { defineStep } from "../runner.mjs";

export const tableAndCalendar = defineStep("table-and-calendar", "table and calendar views of a board: switch, sort, open a card, drag a due date, a viewer cannot drag", ["second-user"], async (ctx) => {
  const { api, apiSend, boardId, clickText, otherPage, page, problems, shot } = ctx;
  const localKey = (date) => `${date.getFullYear()}-${String(date.getMonth() + 1).padStart(2, "0")}-${String(date.getDate()).padStart(2, "0")}`;
  const today = new Date();
  const dueOn = (day) => new Date(today.getFullYear(), today.getMonth(), day, 15, 30);
  const plannedCard = (await api(`/boards/${boardId}`)).cards[0];
  await apiSend("PATCH", `/cards/${plannedCard.id}`, { due_at: dueOn(10).toISOString() });
  const dueOfPlannedCard = async () => new Date((await api(`/cards/${plannedCard.id}`)).due_at).getTime();
  const waitForDue = async (expected, what) => {
    for (let attempt = 0; attempt < 20 && (await dueOfPlannedCard()) !== expected.getTime(); attempt++) await sleep(250);
    if ((await dueOfPlannedCard()) !== expected.getTime()) problems.push(`views: ${what} did not change the due date on the server`);
  };
  /** Drops the calendar chip with the title on a day's cell with synthetic drag events (a real drag needs a pointer the browser treats as native). */
  const dropChipOnDay = (target, title, key) =>
    target.evaluate(
      (title, key) => {
        const chip = [...document.querySelectorAll(".calendar-card")].find((element) => element.textContent === title);
        const cell = document.querySelector(`.calendar-day[data-day="${key}"]`);
        const dataTransfer = new DataTransfer();
        const fire = (element, type) => element.dispatchEvent(new DragEvent(type, { bubbles: true, cancelable: true, dataTransfer }));
        fire(chip, "dragstart");
        fire(cell, "dragover");
        fire(cell, "drop");
        fire(chip, "dragend");
      },
      title,
      key,
    );
  const rowTitles = () => page.$$eval(".card-table-title", (cells) => cells.map((cell) => cell.textContent));
  const switchView = (name) => clickText(".board-header .view-switch button", name);

  await page.goto(`${baseUrl}/b/${boardId}`);
  await page.waitForSelector(".card-front");
  await switchView("Table");
  await page.waitForSelector(".card-table");
  if (!page.url().includes("view=table")) problems.push("views: the table is not in the URL");
  const boardCards = (await api(`/boards/${boardId}`)).cards;
  if ((await rowTitles()).length !== boardCards.length) problems.push(`views: the table has ${(await rowTitles()).length} rows for ${boardCards.length} cards`);
  await clickText(".card-table-sort", "Card");
  const ascending = boardCards.map((card) => card.title).sort((a, b) => a.toLowerCase().localeCompare(b.toLowerCase()));
  if ((await rowTitles()).join("|") !== ascending.join("|")) problems.push(`views: sorting by card gave ${(await rowTitles()).join("|")}`);
  await clickText(".card-table-sort", "Card");
  if ((await rowTitles()).join("|") !== [...ascending].reverse().join("|")) problems.push("views: sorting again did not reverse the order");
  await shot("05e-table");
  await clickText(".card-table-title button", plannedCard.title);
  await page.waitForSelector(".card-dialog");
  if (!page.url().includes("/c/") || !page.url().includes("view=table")) problems.push(`views: opening a row lost the card route or the view (${page.url()})`);
  await page.keyboard.press("Escape");
  await page.waitForSelector(".card-dialog", { hidden: true });
  if (!(await page.$(".card-table"))) problems.push("views: closing the card did not return to the table");
  await page.goto(`${baseUrl}/b/${boardId}`);
  await page.waitForSelector(".card-table");

  await switchView("Calendar");
  await page.waitForSelector(".calendar-grid");
  if (!(await page.$(".calendar-day.today"))) problems.push("views: the calendar does not mark today");
  const chipOnDay = (day) => page.$(`.calendar-day[data-day="${localKey(dueOn(day))}"] .calendar-card`);
  if (!(await chipOnDay(10))) problems.push("views: the card is not on its due day");
  await shot("05f-calendar");
  await dropChipOnDay(page, plannedCard.title, localKey(dueOn(11)));
  await waitForDue(dueOn(11), "dragging a card to another day");
  if (!(await chipOnDay(11))) problems.push("views: the dragged card did not move to the new day");
  const monthTitle = () => page.$eval(".calendar-title", (title) => title.textContent);
  const thisMonth = await monthTitle();
  await page.click('.calendar-bar [aria-label="Next month"]');
  if ((await monthTitle()) === thisMonth) problems.push("views: Next month did not change the month");
  await clickText(".calendar-bar button", "Today");
  if ((await monthTitle()) !== thisMonth) problems.push("views: Today did not come back to this month");
  await clickText(".calendar-bar .view-switch button", "Week");
  await page.waitForSelector(".calendar-grid.week");
  await clickText(".calendar-bar .view-switch button", "Month");

  // A phone scrolls the table and the grid inside their panels, never the page.
  await page.setViewport({ width: 390, height: 780, isMobile: true, hasTouch: true });
  await page.waitForSelector(".calendar-grid");
  await sleep(500);
  if (await page.evaluate(() => document.documentElement.scrollWidth > window.innerWidth)) problems.push("views: the calendar scrolls the page sideways on a phone");
  await switchView("Table");
  await page.waitForSelector(".card-table");
  if (await page.evaluate(() => document.documentElement.scrollWidth > window.innerWidth)) problems.push("views: the table scrolls the page sideways on a phone");
  if (!(await page.$eval(".card-table-scroll", (scroll) => scroll.scrollWidth > scroll.clientWidth))) problems.push("views: the table does not scroll inside its panel on a phone");
  await shot("05g-table-phone");
  await page.setViewport({ width: 1280, height: 800 });
  await page.waitForSelector(".card-table");

  await otherPage.goto(`${baseUrl}/b/${boardId}?view=calendar`);
  await otherPage.waitForSelector(".calendar-grid");
  if (!(await otherPage.$(".calendar-card")) || (await otherPage.$(".calendar-card[draggable='true']"))) problems.push("views: a viewer sees no calendar cards or can drag them");
  await otherPage.goto(`${baseUrl}/b/${boardId}?view=board`);
  await otherPage.waitForSelector(".list-cards");
  Object.assign(ctx, { dropChipOnDay, dueOn, localKey, plannedCard, rowTitles, waitForDue });
});

export const workspaceCards = defineStep("workspace-cards", "workspace cards page: table and calendar over the boards, scope, assigned to me, drag a due date", ["table-and-calendar"], async (ctx) => {
  const { api, boardId, clickText, dropChipOnDay, dueOn, localKey, page, plannedCard, problems, rowTitles, shot, waitForDue } = ctx;
  await page.goto(`${baseUrl}/settings/cards`);
  await page.waitForSelector(".cards-page .card-table");
  if (new URL(page.url()).pathname !== "/cards") problems.push("workspace: /settings/cards did not lead to /cards");
  const rowsMatch = async (query, what) => {
    const expected = (await api(`/me/cards${query}`)).cards.length;
    try {
      await page.waitForFunction((count) => document.querySelectorAll(".card-table-row").length === count, { timeout: 5000 }, expected);
    } catch {
      problems.push(`workspace: ${what} shows ${(await rowTitles()).length} rows, the API lists ${expected}`);
    }
    return expected;
  };
  await rowsMatch("", "all boards");
  if (!(await rowTitles()).includes(plannedCard.title)) problems.push("workspace: the card of the team board is missing");
  if (!(await page.$(".card-table th"))) problems.push("workspace: no table header");
  await shot("05h-workspace-table");
  const scopeSelect = 'select[aria-label="Which boards"]';
  const teamScope = await page.$eval(`${scopeSelect} option[value^="team:"]`, (option) => option.value);
  await page.select(scopeSelect, teamScope);
  if ((await rowsMatch(`?scope=${encodeURIComponent(teamScope)}`, "the team scope")) === 0) problems.push("workspace: the team scope lists nothing");
  await page.select(scopeSelect, "personal");
  await rowsMatch("?scope=personal", "personal boards");
  await page.select(scopeSelect, "all");
  await page.click('.cards-page-bar input[type="checkbox"]');
  await rowsMatch("?assigned=true", "assigned to me");
  if (!page.url().includes("assigned=true")) problems.push("workspace: the filter is not in the URL");
  await page.click('.cards-page-bar input[type="checkbox"]');
  await rowsMatch("", "all boards again");
  await clickText(".card-table-title button", plannedCard.title);
  await page.waitForSelector(".card-dialog");
  if (!new URL(page.url()).pathname.startsWith(`/b/${boardId}/c/`)) problems.push("workspace: a row did not open its card");
  await page.goto(`${baseUrl}/cards?view=calendar`);
  await page.waitForSelector(".cards-page .calendar-grid");
  // The workspace calendar fetches its cards after the grid is drawn, so wait for the chip.
  try {
    await page.waitForSelector(`.calendar-day[data-day="${localKey(dueOn(11))}"] .calendar-card`, { timeout: 5000 });
  } catch {
    problems.push("workspace: the calendar lacks the card on its due day");
  }
  await shot("05i-workspace-calendar");
  await dropChipOnDay(page, plannedCard.title, localKey(dueOn(12)));
  await waitForDue(dueOn(12), "dragging a card in the workspace calendar");
  await page.goto(`${baseUrl}/b/${boardId}?view=board`);
  await page.waitForSelector(".card-front");
});
