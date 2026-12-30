// Steps of the card numbers and board slugs: the numbers on the card face, the /b/LT and
// /b/LT/42 routes and the short /LT-42, the slug address of members, the # picker and the chips of references, the renaming of the slug, and what a
// reader without access sees.
import { baseUrl, watchPage } from "../lib.mjs";
import { defineStep } from "../runner.mjs";

export const cardNumbers = defineStep(
  "card-numbers",
  "card numbers: numbers on the cards, slug routes, the # picker and its chips, a reader without access, renaming the slug",
  ["register"],
  async (ctx) => {
    const { api, apiSend, boardId, browser, clickText, page, problems, settle, shot, unique } = ctx;
    const check = (condition, what) => condition || problems.push(`card numbers: ${what}`);
    const textOf = async (selector) => {
      await page.waitForSelector(selector);
      return page.$eval(selector, (element) => element.textContent);
    };
    await page.emulateMediaFeatures([{ name: "prefers-color-scheme", value: "light" }]);
    await page.setViewport({ width: 1280, height: 800 });

    // A board with numbered cards. Its slug is the initials of its title, or has a digit when
    // another board of the run has them already.
    const board = await apiSend("POST", "/boards", { title: "Lanes Tasks" });
    const slug = board.slug;
    check(/^LT\d*$/.test(slug), `the slug of "Lanes Tasks" is LT, got ${slug}`);
    const todo = await apiSend("POST", `/boards/${board.id}/lists`, { title: "To do" });
    const doing = await apiSend("POST", `/boards/${board.id}/lists`, { title: "Doing" });
    const cards = {};
    for (const [list, title] of [[todo, "Write the plan"], [todo, "Build the migration"], [doing, "Review the picker"]]) {
      cards[title] = await apiSend("POST", `/lists/${list.id}/cards`, { title });
    }
    await page.goto(`${baseUrl}/b/${board.id}?view=board`);
    await page.waitForSelector(".card-front");
    const numbers = await page.$$eval(".card-front .card-number", (spans) => spans.map((span) => span.textContent));
    check(numbers.join() === "#1,#2,#3", `numbers on the card faces: ${numbers}`);

    // Members see the slug and the number in the address, whatever form they opened.
    const pathOf = () => new URL(page.url()).pathname;
    await page.goto(`${baseUrl}/${slug.toLowerCase()}-2`);
    await page.waitForSelector(".card-dialog");
    check(pathOf() === `/b/${slug}/2`, `address after the short link /${slug.toLowerCase()}-2: ${page.url()}`);
    check((await textOf(".card-location .card-ref")) === `${slug}-2`, `the dialog shows ${slug}-2`);
    await page.goto(`${baseUrl}/b/${slug.toLowerCase()}/2`);
    await page.waitForSelector(".card-dialog");
    check(pathOf() === `/b/${slug}/2`, `address after /b/${slug.toLowerCase()}/2: ${page.url()}`);
    await page.goto(`${baseUrl}/b/${board.id}/c/${cards["Build the migration"].id}`);
    await page.waitForFunction((path) => location.pathname === path, {}, `/b/${slug}/2`);
    check((await textOf(".card-location .card-ref")) === `${slug}-2`, "the card of the id link opens");
    // Closing the dialog goes to the slug address of the board, and back does not return to the id form.
    await page.keyboard.press("Escape");
    await page.waitForFunction((path) => location.pathname === path, {}, `/b/${slug}`);
    await page.goBack();
    await page.waitForFunction((path) => location.pathname === path, {}, `/b/${slug}/2`);
    await page.goto(`${baseUrl}/b/${board.id}/c/3`);
    await page.waitForFunction((path) => location.pathname === path, {}, `/b/${slug}/3`);
    await ctx.expectErrorsDuring(/404/, async () => {
      await page.goto(`${baseUrl}/b/NOPE/1`);
      await page.waitForFunction(() => document.querySelector(".page-message")?.textContent.includes("was not found"));
    });

    // The # picker shows the reference in the editor and the chip after the save.
    await page.goto(`${baseUrl}/b/${board.id}/c/${cards["Write the plan"].id}`);
    await page.waitForSelector(".description-placeholder");
    await page.click(".description-placeholder");
    await page.type('textarea[aria-label="Description"]', "Waits for #3");
    await page.waitForSelector(".card-token-picker .card-picker-result");
    await shot("numbers-picker-light");
    await page.keyboard.press("Enter");
    const draft = await page.$eval('textarea[aria-label="Description"]', (field) => field.value);
    check(draft === `Waits for #${slug}-3 `, `the editor shows the picked card as #${slug}-3: ${draft}`);
    // The picker puts the caret behind the token in an animation frame; text typed before that lands in front of it.
    // Its frame callback is queued first, so this one runs after it.
    await page.evaluate(() => new Promise((resolve) => requestAnimationFrame(resolve)));
    await page.keyboard.type("and #hello");
    await page.waitForSelector(".card-token-picker .card-picker-empty");
    await page.keyboard.press("Escape"); // closes the picker; the text stays
    await clickText(".card-section .button.primary", "Save");
    await page.waitForSelector(".description-view .chat-chip-card");
    check((await textOf(".description-view .chat-chip-card")) === `#${slug}-3`, `the chip shows #${slug}-3`);
    const stored = (await api(`/cards/${cards["Write the plan"].id}`)).description;
    check(stored === `Waits for #card:${cards["Review the picker"].id} and #hello`, `the description is stored with the token: ${stored}`);
    await page.click(".description-view .chat-chip-card");
    await page.waitForFunction((path) => location.pathname === path, {}, `/b/${slug}/3`);

    // A comment with a reference.
    await page.goto(`${baseUrl}/b/${board.id}/c/${cards["Build the migration"].id}`);
    await page.waitForSelector('textarea[aria-label="Write a comment"]');
    await page.type('textarea[aria-label="Write a comment"]', `see #${slug}-1`);
    await page.waitForSelector(".card-token-picker .card-picker-result");
    await page.keyboard.press("Enter");
    await clickText(".comment-new .button.primary", "Save");
    await page.waitForSelector(".comment-body .chat-chip-card");
    check((await textOf(".comment-body .chat-chip-card")) === `#${slug}-1`, `the comment shows #${slug}-1`);
    await shot("numbers-card-light");

    // A reader without access to a referenced card sees #hidden card.
    const secret = await apiSend("POST", "/boards", { title: "Secret plans" });
    const secretList = await apiSend("POST", `/boards/${secret.id}/lists`, { title: "Plans" });
    const secretCard = await apiSend("POST", `/lists/${secretList.id}/cards`, { title: "Layoff list" });
    await apiSend("PATCH", `/cards/${cards["Build the migration"].id}`, { description: `Compare #card:${cards["Write the plan"].id} with #card:${secretCard.id}` });
    const bobContext = await browser.createBrowserContext();
    const bobPage = await bobContext.newPage();
    await bobPage.setViewport({ width: 1280, height: 800 });
    watchPage(bobPage, problems, { label: "card numbers: reader", isExpected: (text) => text.includes("404") || text.includes("401") });
    await bobPage.goto(`${baseUrl}/register`);
    const bob = await apiSend("POST", "/auth/register", { email: `numbers-${unique}@example.com`, name: "Numbers Reader", password: "correct horse battery" }, bobPage);
    await apiSend("POST", `/boards/${board.id}/members`, { user_id: bob.id, role: "editor" });
    await bobPage.goto(`${baseUrl}/b/${board.id}/c/${cards["Build the migration"].id}`);
    await bobPage.waitForSelector(".description-view .chat-chip");
    const chips = await bobPage.$$eval(".description-view .chat-chip", (spans) => spans.map((span) => span.textContent));
    check(chips.join() === `#${slug}-1,#hidden card`, `chips for a reader without access: ${chips}`);
    check((await bobPage.evaluate(async () => (await fetch("/api/refs/SECRET-1")).status)) === 404, "an unknown reference answers 404");
    await shot("numbers-hidden-light");
    await bobContext.close();

    // Renaming the slug keeps the old one as an alias.
    await page.goto(`${baseUrl}/b/${board.id}/settings/owner`);
    // A locator acts on the current input; the page renders again once the settings are loaded.
    await page.locator('input[aria-label="Short name"]').fill("tasks");
    await clickText(".settings-section .row .button", "Rename");
    await page.waitForFunction((slug) => [...document.querySelectorAll(".settings-section code")].some((code) => code.textContent === slug), {}, slug);
    await shot("numbers-slug-light");
    await page.goto(`${baseUrl}/b/${slug}/1`);
    await page.waitForSelector(".card-dialog");
    check((await textOf(".card-location .card-ref")) === "TASKS-1", "the old slug leads to the card, now called TASKS-1");
    check(pathOf() === "/b/TASKS/1", `the old slug is replaced by the new one in the address: ${page.url()}`);
    // Deep links to a settings page by id, in lower case and by the old slug end on that page of the slug address.
    for (const segment of [board.id, "tasks", slug]) {
      await page.goto(`${baseUrl}/b/${segment}/settings/people`);
      await page.waitForFunction((path) => location.pathname === path, {}, "/b/TASKS/settings/people");
      check((await textOf(".settings-page h1")) === "People and teams", `/b/${segment}/settings/people opens the People and teams page`);
    }

    // The table has a # column, and the filter finds a number.
    await page.goto(`${baseUrl}/b/${board.id}?view=table&q=3`);
    await page.waitForSelector(".card-table");
    const rows = await page.$$eval(".card-table tbody tr .card-ref", (cells) => cells.map((cell) => cell.textContent));
    check(rows.join() === "#3", `the filter 3 finds card 3: ${rows}`);
    await shot("numbers-table-light");

    // Dark and phone.
    await page.emulateMediaFeatures([{ name: "prefers-color-scheme", value: "dark" }]);
    await page.goto(`${baseUrl}/b/${board.id}?view=board`);
    await page.waitForSelector(".card-front");
    await settle();
    await shot("numbers-board-dark");
    await page.goto(`${baseUrl}/b/${board.id}/c/${cards["Write the plan"].id}`);
    await page.waitForSelector(".description-view .chat-chip-card");
    await settle();
    await shot("numbers-card-dark");
    await page.emulateMediaFeatures([{ name: "prefers-color-scheme", value: "light" }]);
    await page.setViewport({ width: 390, height: 800, isMobile: true, hasTouch: true });
    await page.goto(`${baseUrl}/b/${board.id}/c/${cards["Write the plan"].id}`);
    await page.waitForSelector(".description-view .chat-chip-card");
    await settle();
    await shot("numbers-card-phone");
    await page.goto(`${baseUrl}/b/${board.id}/settings/owner`);
    await page.waitForSelector(".settings-section code");
    await settle();
    await shot("numbers-slug-phone");
    await page.setViewport({ width: 1280, height: 800 });

    // The later steps expect the board of the run, and no more boards than it made.
    await apiSend("DELETE", `/boards/${board.id}`);
    await apiSend("DELETE", `/boards/${secret.id}`);
    // A run of only this step has no board of the run.
    await page.goto(boardId ? `${baseUrl}/b/${boardId}` : baseUrl);
    await page.waitForSelector(boardId ? ".board-header" : ".topbar");
  },
  { expects: [/404/] },
);
