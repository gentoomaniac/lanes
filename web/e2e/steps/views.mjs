// Steps of the table and calendar views of a board and of the workspace cards page.
import { baseUrl, isCardAddress, waitUntil } from "../lib.mjs";
import { defineStep } from "../runner.mjs";

export const tableAndCalendar = defineStep("table-and-calendar", "table and calendar views of a board: switch, sort, open a card, drag a due date, a viewer cannot drag", ["second-user"], async (ctx) => {
  const { api, apiSend, boardId, clickText, otherPage, page, problems, settle, shot, switchViewport } = ctx;
  const localKey = (date) => `${date.getFullYear()}-${String(date.getMonth() + 1).padStart(2, "0")}-${String(date.getDate()).padStart(2, "0")}`;
  const today = new Date();
  const dueOn = (day) => new Date(today.getFullYear(), today.getMonth(), day, 15, 30);
  const plannedCard = (await api(`/boards/${boardId}`)).cards[0];
  await apiSend("PATCH", `/cards/${plannedCard.id}`, { due_at: dueOn(10).toISOString() });
  const dueOfPlannedCard = async () => new Date((await api(`/cards/${plannedCard.id}`)).due_at).getTime();
  const waitForDue = async (expected, what) => {
    if (!(await waitUntil(async () => (await dueOfPlannedCard()) === expected.getTime(), { timeoutMs: 5000, pollMs: 250 }))) problems.push(`views: ${what} did not change the due date on the server`);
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
  if (!isCardAddress(page.url()) || !page.url().includes("view=table")) problems.push(`views: opening a row lost the card route or the view (${page.url()})`);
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
  await switchViewport({ width: 390, height: 780, isMobile: true, hasTouch: true });
  await page.waitForSelector(".calendar-grid");
  await settle();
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
  const { api, apiSend, boardId, clickText, dropChipOnDay, dueOn, localKey, page, plannedCard, problems, shot, switchViewport, waitForDue } = ctx;
  const rowTitles = () => page.$$eval(".workspace-title", (cells) => cells.map((cell) => cell.textContent));
  // The filters sit in a popover; open it before using them.
  const clickShowDone = (target) => target.$$eval(".cards-filter-popover label", (labels) => labels.find((label) => label.textContent.includes("Show done cards")).querySelector("input").click());
  const openFilters = async () => {
    if (!(await page.$(".cards-filter-menu[open]"))) await page.click(".cards-filter-button");
  };
  const waitForTitles = async (expected, what) => {
    try {
      await page.waitForFunction((titles) => JSON.stringify([...document.querySelectorAll(".workspace-title")].map((cell) => cell.textContent).sort()) === JSON.stringify(titles), { timeout: 5000 }, [...expected].sort());
    } catch {
      problems.push(`workspace: ${what} shows ${JSON.stringify(await rowTitles())}, expected ${JSON.stringify(expected)}`);
    }
  };
  await page.goto(`${baseUrl}/settings/cards`);
  await page.waitForSelector(".cards-page .workspace-table");
  if (new URL(page.url()).pathname !== "/cards") problems.push("workspace: /settings/cards did not lead to /cards");
  const rowsMatch = async (query, what) => {
    // The page hides done cards unless it is asked not to.
    const expected = (await api(`/me/cards${query}${query ? "&" : "?"}done=hide`)).cards.length;
    try {
      await page.waitForFunction((count) => document.querySelectorAll(".workspace-row").length === count, { timeout: 5000 }, expected);
    } catch {
      problems.push(`workspace: ${what} shows ${(await rowTitles()).length} rows, the API lists ${expected}`);
    }
    return expected;
  };
  await rowsMatch("", "all boards");
  if (!(await rowTitles()).includes(plannedCard.title)) problems.push("workspace: the card of the team board is missing");
  if (!(await page.$(".workspace-table th"))) problems.push("workspace: no table header");
  await shot("05h-workspace-table");
  const scopeSelect = 'select[aria-label="Which boards"]';
  const teamScope = await page.$eval(`${scopeSelect} option[value^="team:"]`, (option) => option.value);
  await openFilters();
  await page.select(scopeSelect, teamScope);
  if ((await rowsMatch(`?scope=${encodeURIComponent(teamScope)}`, "the team scope")) === 0) problems.push("workspace: the team scope lists nothing");
  await page.select(scopeSelect, "personal");
  await rowsMatch("?scope=personal", "personal boards");
  await page.select(scopeSelect, "all");
  await page.click('.cards-filter-popover input[type="checkbox"]');
  await rowsMatch("?assigned=true", "assigned to me");
  if (!page.url().includes("assigned=true")) problems.push("workspace: the filter is not in the URL");
  await page.click('.cards-filter-popover input[type="checkbox"]');
  await rowsMatch("", "all boards again");

  // Done cards are hidden, the checkbox shows them, the title filter narrows the table.
  const firstListId = (await api(`/boards/${boardId}`)).lists[0].id;
  const doneCard = await apiSend("POST", `/lists/${firstListId}/cards`, { title: "Filter done card" });
  await apiSend("PATCH", `/cards/${doneCard.id}`, { due_complete: true });
  await apiSend("POST", `/lists/${firstListId}/cards`, { title: "Filter open card" });
  await page.goto(`${baseUrl}/cards`);
  await page.waitForSelector(".workspace-row");
  if ((await rowTitles()).includes("Filter done card")) problems.push("workspace: a done card is shown by default");
  if (!(await rowTitles()).includes("Filter open card")) problems.push("workspace: an open card is missing");
  await openFilters();
  await clickShowDone(page);
  await page.waitForFunction(() => [...document.querySelectorAll(".workspace-title")].some((cell) => cell.textContent === "Filter done card"), { timeout: 5000 }).catch(() => problems.push("workspace: Show done cards did not show the done card"));
  if (!page.url().includes("done=show")) problems.push("workspace: showing done cards is not in the URL");
  await page.type('.cards-filter-popover input[type="search"]', "Filter open");
  await waitForTitles(["Filter open card"], "the title filter");
  if (!page.url().includes("q=Filter+open")) problems.push("workspace: the title filter is not in the URL");
  await page.click(".cards-page-bar > button.board-button");
  await waitForTitles((await api("/me/cards?done=show")).cards.map((card) => card.title), "cleared filters");
  // The toggle marks a card done; with done cards hidden it leaves the list.
  await page.goto(`${baseUrl}/cards`);
  await page.waitForSelector(".workspace-row");
  await page.$$eval(".workspace-row", (rows) => rows.find((row) => row.querySelector(".workspace-title").textContent === "Filter open card").querySelector(".done-toggle").click());
  await waitForTitles((await rowTitles()).filter((title) => title !== "Filter open card"), "the done toggle");
  if (!(await waitUntil(async () => (await api(`/cards/${(await api(`/boards/${boardId}`)).cards.find((card) => card.title === "Filter open card").id}`)).due_complete === true, { timeoutMs: 5000, pollMs: 250 }))) problems.push("workspace: the done toggle did not save");
  await page.goto(`${baseUrl}/cards`);
  await page.waitForSelector(".workspace-row");
  await clickText(".workspace-title", plannedCard.title);
  await page.waitForSelector(".card-dialog");
  if (!/^\/b\/[A-Z0-9]+\/\d+$/.test(new URL(page.url()).pathname)) problems.push("workspace: a row did not open its card");
  // Screenshots of the table with every kind of detail: light, dark and phone width.
  const me = await api("/me");
  const label = await apiSend("POST", `/boards/${boardId}/labels`, { name: "Design", color: "blue" });
  const richCard = await apiSend("POST", `/lists/${firstListId}/cards`, { title: "Filter rich card with a long title that has to wrap onto a second line" });
  await apiSend("PATCH", `/cards/${richCard.id}`, { due_at: new Date(Date.now() - 3 * 86400000).toISOString() });
  await apiSend("PUT", `/cards/${richCard.id}/labels/${label.id}`);
  await apiSend("PUT", `/cards/${richCard.id}/members/${me.id}`);
  const checklist = await apiSend("POST", `/cards/${richCard.id}/checklists`, { title: "Steps" });
  await apiSend("POST", `/checklists/${checklist.id}/items`, { text: "One", done: true });
  await apiSend("POST", `/checklists/${checklist.id}/items`, { text: "Two", done: false });
  const shootTable = async (name) => {
    await page.goto(`${baseUrl}/cards?done=show`);
    await page.waitForSelector(".workspace-row");
    for (const theme of ["light", "dark"]) {
      await page.evaluate((theme) => (document.documentElement.dataset.theme = theme), theme);
      await shot(`${name}-${theme}`);
    }
    await page.evaluate(() => (document.documentElement.dataset.theme = "light"));
  };
  await shootTable("05h2-workspace-table-rich");
  if (await page.$(".cards-filter-menu")) {
    await page.click(".cards-filter-button");
    await shot("05h3-workspace-filter-popover");
  }
  await switchViewport({ width: 390, height: 780, isMobile: true, hasTouch: true });
  await shootTable("05h4-workspace-table-phone");
  if (await page.evaluate(() => document.documentElement.scrollWidth > window.innerWidth)) problems.push("workspace: the table scrolls sideways on a phone");
  await switchViewport({ width: 1280, height: 800 });

  // The layout setting: compact is chosen on the preferences page, is denser and fits a phone.
  await page.goto(`${baseUrl}/cards?done=show`);
  await page.waitForSelector(".workspace-row");
  const rowHeight = () => page.$eval(".workspace-row", (row) => row.getBoundingClientRect().height);
  const standardRowHeight = await rowHeight();
  for (const theme of ["forest", "ember"]) {
    await apiSend("PATCH", "/me", { color_theme: theme });
    await shootTable(`05h6-workspace-standard-${theme}`);
  }
  await apiSend("PATCH", "/me", { color_theme: "" });
  await page.goto(`${baseUrl}/settings/preferences`);
  await page.waitForSelector('input[name="cards-table"]');
  await page.$$eval('input[name="cards-table"]', (inputs) => inputs[1].click());
  if (!(await waitUntil(async () => (await api("/me")).cards_table === "compact", { timeoutMs: 5000, pollMs: 250 }))) problems.push("workspace: the preferences page did not save the compact layout");
  await shootTable("05h5-workspace-compact");
  if (!(await page.$(".compact-table"))) problems.push("workspace: the compact setting shows no compact table");
  else if ((await rowHeight()) >= standardRowHeight) problems.push("workspace: a compact row is not lower than a standard one");
  await page.click(".compact-sort");
  if (!page.url().includes("sort=title")) problems.push("workspace: a compact header does not set the sort");
  await switchViewport({ width: 390, height: 780, isMobile: true, hasTouch: true });
  await shootTable("05h7-workspace-compact-phone");
  if (await page.evaluate(() => document.documentElement.scrollWidth > window.innerWidth)) problems.push("workspace: the compact table scrolls sideways on a phone");
  await switchViewport({ width: 1280, height: 800 });
  await apiSend("PATCH", "/me", { cards_table: "standard" });

  for (const card of (await api(`/boards/${boardId}`)).cards.filter((card) => card.title.startsWith("Filter "))) await apiSend("PATCH", `/cards/${card.id}`, { archived: true });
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
