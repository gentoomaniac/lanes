// The automation of a list: two rules that label, mark and move the cards added to the list.
import { defineStep } from "../runner.mjs";

export const automation = defineStep(
  "automation",
  "list automation: two rules label, mark and move a card added to a list; the activity and the linked cards show it",
  ["card-links"],
  async (ctx) => {
    const { answerConfirm, api, apiSend, boardId, clickText, clickWhenStable, openBoardSettings, page, problems, shot, waitForApi, waitForText } = ctx;
    const openAutomation = async (listTitle) => {
      await page.click(`.list[aria-label="${listTitle}"] button[title="List actions"]`);
      await clickText(".popover .menu-item", "Automation…");
      await page.waitForSelector(".automation-dialog");
    };
    // The rules are the sections of the dialog, numbered from 1.
    const rule = (number) => `section.automation-rule:nth-of-type(${number})`;
    const addAction = async (number, menuText) => {
      await clickText(`${rule(number)} button`, "Add action");
      await clickText(".popover .menu-item", menuText);
    };
    const lastRow = (number) => `${rule(number)} .automation-row:last-child`;
    const saveRule = async (number) => {
      const saved = waitForApi("POST", "/lists/");
      await page.click(`${rule(number)} button.primary`);
      await saved;
    };

    // Two rules are allowed for the test; the second is added by hand and swapped to the front.
    await apiSend("PATCH", "/admin/settings", { automation_rules_per_list: 2 });
    await openAutomation("To do");

    // Rule 1 moves the card on to the second list.
    await clickText(".automation-dialog button", "Add rule");
    await addAction(1, "Move the card to");
    const doingId = await page.$$eval(`${lastRow(1)} select option`, (options) => options.find((option) => option.textContent === "Doing")?.value);
    await page.select(`${lastRow(1)} select`, doingId);
    await saveRule(1);

    // Rule 2 adds a label and sets the marker; it is moved up to run first.
    await clickText(".automation-dialog button", "Add rule");
    await addAction(2, "Add the label");
    const labelId = await page.$eval(`${lastRow(2)} select option:not([value=""])`, (option) => option.value);
    await page.select(`${lastRow(2)} select`, labelId);
    await addAction(2, "Set the marker");
    await clickText(`${lastRow(2)} button`, "Choose…");
    await page.click('.popover .emoji-button[title="check mark button"]');
    await saveRule(2);
    const ordered = waitForApi("PUT", "/lists/");
    // The button is disabled while the rule saves, and the dialog renders again from the answer.
    await clickWhenStable('button[aria-label="Move rule 2 up"]');
    await ordered;
    await page.waitForFunction(
      (selector) => document.querySelector(selector)?.textContent.includes("Add the label"),
      {},
      rule(1),
    );
    await shot("05i-list-automation-dialog");
    await clickText(".automation-dialog .dialog-footer button", "Close");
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

    // Removing the rules takes the bolt away; the card of the test goes with it.
    await openAutomation("To do");
    for (const remaining of [1, 0]) {
      await clickText(`${rule(1)} button`, "Remove rule");
      await answerConfirm("Remove rule");
      await page.waitForFunction((count) => document.querySelectorAll(".automation-rule").length === count, {}, remaining);
    }
    await clickText(".automation-dialog .dialog-footer button", "Close");
    await page.waitForSelector(".automation-dialog", { hidden: true });
    await page.waitForSelector('.list[aria-label="To do"] .list-automation-mark', { hidden: true });

    // The clean-up: the dialog counts what one day would archive (nothing here, the cards are new),
    // saves it, and the list shows the bolt. The sweep itself is covered by the Go tests.
    const cleanupDays = ".automation-cleanup input";
    await openAutomation("To do");
    // A locator acts on the current input; the dialog renders again once the clean-up is loaded.
    await page.locator(cleanupDays).fill("1");
    await waitForText(".automation-cleanup .cleanup-preview", "0 cards would be archived right away");
    const savedCleanup = waitForApi("PUT", "/lists/");
    await clickText(".automation-cleanup button", "Save clean-up");
    await savedCleanup;
    await clickText(".automation-dialog .dialog-footer button", "Close");
    await page.waitForSelector(".automation-dialog", { hidden: true });
    await page.waitForSelector('.list[aria-label="To do"] .list-automation-mark[title*="archives cards after 1 day"]');
    await openAutomation("To do");
    await waitForText(".automation-cleanup .hint", "Set up by");
    await clickText(".automation-cleanup button", "Remove clean-up");
    await answerConfirm("Remove clean-up");
    await page.waitForFunction(() => [...document.querySelectorAll(".automation-cleanup button")].find((button) => button.textContent === "Remove clean-up")?.disabled);
    await clickText(".automation-dialog .dialog-footer button", "Close");
    await page.waitForSelector(".automation-dialog", { hidden: true });
    await page.waitForSelector('.list[aria-label="To do"] .list-automation-mark', { hidden: true });
    await apiSend("PATCH", "/admin/settings", { automation_rules_per_list: 1 });
    await apiSend("PATCH", `/cards/${automatedId}`, { archived: true });
    await apiSend("DELETE", `/cards/${automatedId}`);
    await page.waitForFunction(() => ![...document.querySelectorAll(".card-front")].some((card) => card.textContent.includes("Automated")));
  },
);
