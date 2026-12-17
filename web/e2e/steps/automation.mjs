// The automation of a list: a rule that labels, marks and moves the cards added to the list.
import { defineStep } from "../runner.mjs";

export const automation = defineStep(
  "automation",
  "list automation: a rule labels, marks and moves a card added to a list; the activity and the linked cards show it",
  ["card-links"],
  async (ctx) => {
    const { answerConfirm, api, apiSend, boardId, clickText, openBoardSettings, page, problems, shot, waitForApi, waitForText } = ctx;
    const openAutomation = async (listTitle) => {
      await page.click(`.list[aria-label="${listTitle}"] button[title="List actions"]`);
      await clickText(".popover .menu-item", "Automation…");
      await page.waitForSelector(".automation-dialog");
    };
    const addAction = async (menuText) => {
      await clickText(".automation-dialog button", "Add action");
      await clickText(".popover .menu-item", menuText);
    };
    const lastRow = ".automation-row:last-child";

    // The rule of the first list: add a label, set the marker, move the card on to the second list.
    await openAutomation("To do");
    await addAction("Add the label");
    const labelId = await page.$eval(`${lastRow} select option:not([value=""])`, (option) => option.value);
    await page.select(`${lastRow} select`, labelId);
    await addAction("Set the marker");
    await clickText(`${lastRow} button`, "Choose…");
    await page.click('.popover .emoji-button[title="check mark button"]');
    await addAction("Move the card to the end of");
    const doingId = await page.$$eval(`${lastRow} select option`, (options) => options.find((option) => option.textContent === "Doing")?.value);
    await page.select(`${lastRow} select`, doingId);
    await shot("05i-list-automation-dialog");
    const saved = waitForApi("PUT", "/lists/");
    await clickText(".automation-dialog button.primary", "Save");
    await saved;
    await page.waitForSelector(".automation-dialog", { hidden: true });
    await page.waitForSelector('.list[aria-label="To do"] .list-automation-mark');

    // A card added to the list ends up in the second list, labelled and marked.
    await clickText('.list[aria-label="To do"] .composer-open', "Add a card");
    await page.type('.list[aria-label="To do"] .composer-input', "Automated");
    await page.keyboard.press("Enter");
    await page.waitForFunction(() =>
      [...document.querySelectorAll('.list[aria-label="Doing"] .card-front')].some(
        (card) => card.textContent.includes("Automated") && card.querySelector(".card-title .card-marker") && card.querySelector(".label-chip"),
      ),
    );
    await page.keyboard.press("Escape");
    if ((await page.$$eval('.list[aria-label="To do"] .card-front', (cards) => cards.filter((card) => card.textContent.includes("Automated")).length)) !== 0) {
      problems.push("automation: the card is still in the list it was added to");
    }
    await shot("05j-list-automation-result");

    // The marker shows in the linked cards of a card linked to it.
    const view = await api(`/boards/${boardId}`);
    const shipId = view.cards.find((card) => card.title === "Ship it").id;
    const automatedId = view.cards.find((card) => card.title === "Automated").id;
    const relatesTo = (await api("/link-types")).find((type) => type.outward_name === "relates to").id;
    await apiSend("POST", `/cards/${shipId}/links`, { link_type_id: relatesTo, other_card_id: automatedId, direction: "outward" });
    await (await ctx.cardFrontWithTitle("Ship it")).click();
    await page.waitForSelector(".card-dialog .link-row");
    await page.waitForFunction(() => [...document.querySelectorAll(".card-dialog .link-row")].some((row) => row.textContent.includes("Automated") && row.querySelector(".card-marker")));
    await page.keyboard.press("Escape");
    await page.waitForSelector(".card-dialog", { hidden: true });

    // The run is in the activity of the board.
    await openBoardSettings("activity");
    await clickText(".settings-page button", "Open activity");
    await waitForText(".side-panel .archive-item", 'ran the automation of "To do"');
    await page.keyboard.press("Escape");
    await page.waitForSelector(".side-panel", { hidden: true });

    // Removing the automation takes the bolt away; the card of the test goes with it.
    await openAutomation("To do");
    await clickText(".automation-dialog button", "Remove automation");
    await answerConfirm("Remove automation");
    await page.waitForSelector(".automation-dialog", { hidden: true });
    await page.waitForSelector('.list[aria-label="To do"] .list-automation-mark', { hidden: true });
    await apiSend("PATCH", `/cards/${automatedId}`, { archived: true });
    await apiSend("DELETE", `/cards/${automatedId}`);
    await page.waitForFunction(() => ![...document.querySelectorAll(".card-front")].some((card) => card.textContent.includes("Automated")));
  },
);
