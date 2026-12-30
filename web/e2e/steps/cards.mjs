// Steps of the team, the board and its cards: creating them, the card dialog, attachments, search, filters and links.
import { writeFileSync } from "node:fs";
import { boardIdOfPage, isCardAddress, waitUntil } from "../lib.mjs";
import { defineStep } from "../runner.mjs";

export const team = defineStep("team", "create team", ["register"], async (ctx) => {
  const { clickText, page, shot, typeInto } = ctx;
  await clickText(".topbar button", "Create");
  await clickText(".popover .menu-item", "Create team");
  await typeInto('.dialog input', "Platform");
  await page.click(".dialog button.primary");
  await page.waitForSelector(".tile-create");
  await shot("01-team");
});

export const board = defineStep("board", "create board in the team", ["team"], async (ctx) => {
  const { clickText, page, typeInto } = ctx;
  await clickText(".tile-create", "Create new board");
  await typeInto('.dialog input[required]', "Sprint board");
  await page.click(".dialog .swatch:nth-child(11)");
  await page.click(".dialog button.primary");
  await page.waitForSelector(".board-page");
});

export const listsAndCards = defineStep("lists-and-cards", "add lists and cards", ["board"], async (ctx) => {
  const { clickText, page, shot, typeInto, waitForText } = ctx;
  for (const title of ["To do", "Doing", "Done"]) {
    if (title === "To do") await clickText(".composer-open", "Add a list");
    await typeInto(".add-list .composer-input", title);
    await page.keyboard.press("Enter");
    await page.waitForSelector(`.list[aria-label="${title}"]`);
  }
  await page.keyboard.press("Escape");
  const cardTitles = ["Write the spec", "Build the thing", "Ship it"];
  for (const title of cardTitles) {
    if (!(await page.$(".list-footer .composer-input"))) await clickText(".list-footer .composer-open", "Add a card");
    await page.type(".list-footer .composer-input", title);
    await page.keyboard.press("Enter");
    await waitForText(".card-front", title);
  }
  await page.keyboard.press("Escape");
  await shot("02-board");
});

export const dragCard = defineStep("drag-card", "drag a card to another list", ["lists-and-cards"], async (ctx) => {
  const { api, drag, page, problems, shot } = ctx;
  const firstCard = await page.$(".card-front");
  const secondList = (await page.$$(".list-cards"))[1];
  await drag(firstCard, secondList);
  const view = await api(`/boards/${await boardIdOfPage(page, api)}`);
  const moved = view.cards.find((card) => card.title === "Write the spec");
  const doingList = view.lists.find((list) => list.title === "Doing");
  if (moved.list_id !== doingList.id) problems.push("drag: card was not moved to the second list on the server");
  await shot("03-after-drag");
});

export const dragEdgeScroll = defineStep("drag-edge-scroll", "drag a card to a list that is off screen on a phone", ["drag-card"], async (ctx) => {
  const { api, apiSend, page, problems, switchViewport, waitForApi } = ctx;
  await switchViewport({ width: 390, height: 780, isMobile: true, hasTouch: true });
  // The viewport switch reloads the page; the card is read when it is there, not from a handle of the render before.
  const box = await page
    .locator(".list-cards .card-front")
    .map((card) => card.getBoundingClientRect().toJSON())
    .setTimeout(10000)
    .wait();
  const x = box.x + box.width / 2;
  const y = box.y + box.height / 2;
  // The long press starts the drag; the card shows it with the class.
  await page.touchscreen.touchStart(x, y);
  await page.waitForSelector(".card-front.dragging");
  await page.touchscreen.touchMove(x + 5, y + 5);
  await page.touchscreen.touchMove(385, y);
  // The board scrolls on its own while the finger rests at the edge, until the third list is in view.
  await page.waitForFunction(() => document.querySelectorAll(".list-cards")[2].getBoundingClientRect().left < 200);
  const done = await (await page.$$(".list-cards"))[2].boundingBox();
  await page.touchscreen.touchMove(done.x + done.width / 2, done.y + 20);
  await page.waitForSelector(".list-cards.drop-target");
  const moved = waitForApi("POST", "/cards/");
  await page.touchscreen.touchEnd();
  await moved;
  const view = await api(`/boards/${await boardIdOfPage(page, api)}`);
  const doneList = view.lists.find((list) => list.title === "Done");
  const movedCard = view.cards.find((candidate) => candidate.list_id === doneList.id);
  if (!movedCard) problems.push("drag edge scroll: the card was not moved to the list that was off screen");
  else await apiSend("POST", `/cards/${movedCard.id}/move`, { list_id: view.lists.find((list) => list.title === "To do").id, index: 0 }); // later steps expect it there
  await switchViewport({ width: 1280, height: 800 });
  await page.waitForSelector(".card-front");
});

export const cardDetail = defineStep("card-detail", "open the card detail", ["drag-card"], async (ctx) => {
  const { page, problems } = ctx;
  await page.click(".card-front");
  await page.waitForSelector(".card-dialog");
  if (!/^\/b\/[A-Z0-9]+\/\d+$/.test(new URL(page.url()).pathname)) problems.push(`card dialog did not change the URL to the number form: ${page.url()}`);
});

export const cardEdit = defineStep("card-edit", "edit description, labels, members, dates and cover", ["card-detail"], async (ctx) => {
  const { clickText, page, problems, step, waitForApi } = ctx;
  await page.click(".description-placeholder");
  await page.type(".card-dialog textarea", "Some **bold** text\n\n- one\n- two");
  await clickText(".card-dialog .segmented button", "Preview");
  if (!(await page.$(".description-preview strong"))) problems.push("description preview did not render Markdown");
  step("Ctrl+Enter saves the description");
  await clickText(".card-dialog .segmented button", "Write");
  await page.focus('.card-dialog textarea[aria-label="Description"]');
  const descriptionSaved = waitForApi("PATCH", "/cards/");
  await page.keyboard.down("Control");
  await page.keyboard.press("Enter");
  await page.keyboard.up("Control");
  await page.waitForSelector(".card-dialog .description-view strong");
  await descriptionSaved;
  await clickText(".quick-action", "Labels");
  await page.click(".popover .label-row:nth-child(1) input");
  await page.click(".popover .label-row:nth-child(4) input");
  await page.keyboard.press("Escape");
  await clickText(".quick-action", "Members");
  await page.click(".popover .picker-row input");
  await page.keyboard.press("Escape");
  await clickText(".quick-action", "Dates");
  const dateSaved = waitForApi("PATCH", "/cards/");
  await page.$eval('.popover label:nth-child(2) input', (input) => {
    const setter = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value").set;
    setter.call(input, new Date(Date.now() + 3600_000 * 5).toISOString().slice(0, 16));
    input.dispatchEvent(new Event("input", { bubbles: true }));
  });
  await dateSaved;
  await page.keyboard.press("Escape");
  await clickText(".quick-action", "Cover");
  const coverSaved = waitForApi("PATCH", "/cards/");
  await page.click('.popover [aria-label="Cover blue"]');
  await coverSaved;
  await clickText(".quick-action", "Marker");
  const markerSaved = waitForApi("PATCH", "/cards/");
  await page.click('.popover .emoji-button[title="check mark button"]');
  await markerSaved;
  await page.waitForSelector(".card-dialog-title .card-marker");
});

export const checklistComment = defineStep("checklist-comment", "checklist and comment", ["card-edit"], async (ctx) => {
  const { clickText, page, settle, shot, step, waitForText } = ctx;
  await clickText(".quick-action", "Checklist");
  await page.click(".popover button.primary");
  await page.waitForSelector(".checklist");
  for (const item of ["Draft", "Review"]) {
    if (!(await page.$(".checklist .composer-input"))) await clickText(".checklist .composer-open", "Add an item");
    await page.type(".checklist .composer-input", item);
    await page.keyboard.press("Enter");
    await waitForText(".checklist-item", item);
  }
  await page.keyboard.press("Escape");
  await page.click(".checklist-item input");
  await page.type('.card-dialog textarea[aria-label="Write a comment"]', "Looks *good* to me");
  step("Ctrl+Enter saves the comment");
  await page.keyboard.down("Control");
  await page.keyboard.press("Enter");
  await page.keyboard.up("Control");
  await page.waitForSelector(".comment");
  await settle();
  await shot("04-card-light");
});

export const cardActivity = defineStep("card-activity", "card activity: the feed lists the changes next to the comment, and can show only comments", ["checklist-comment"], async (ctx) => {
  const { page } = ctx;
  await page.waitForSelector(".card-dialog .activity-entry");
  await page.click(".activity-filter input");
  await page.waitForFunction(() => !document.querySelector(".card-dialog .activity-entry") && document.querySelector(".card-dialog .comment"));
  await page.click(".activity-filter input");
  await page.waitForSelector(".card-dialog .activity-entry");
});

export const attachments = defineStep("attachments", "attachments: upload an image, make it cover, upload and download a text file", ["card-activity"], async (ctx) => {
  const { clickText, page, problems, shot, shotsDir } = ctx;
  const photoPath = `${shotsDir}/e2e-photo.png`;
  const photoBase64 = await page.evaluate(() => {
    const canvas = document.createElement("canvas");
    canvas.width = 320;
    canvas.height = 200;
    const context = canvas.getContext("2d");
    const gradient = context.createLinearGradient(0, 0, 320, 200);
    gradient.addColorStop(0, "#f9a03f");
    gradient.addColorStop(1, "#8e44ad");
    context.fillStyle = gradient;
    context.fillRect(0, 0, 320, 200);
    return canvas.toDataURL("image/png").split(",")[1];
  });
  writeFileSync(photoPath, Buffer.from(photoBase64, "base64"));
  const notesPath = `${shotsDir}/e2e-notes.txt`;
  writeFileSync(notesPath, "plain notes\n");
  await (await page.$('input[aria-label="Upload attachments"]')).uploadFile(photoPath);
  await page.waitForSelector(".attachment-row img");
  await clickText(".attachment-row button", "Make cover");
  await page.waitForSelector(".card-dialog-cover-image");
  await (await page.$('input[aria-label="Upload attachments"]')).uploadFile(notesPath);
  await page.waitForFunction(() => document.querySelectorAll("a.attachment-name").length === 2);
  const notes = await page.evaluate(async () => {
    const link = [...document.querySelectorAll("a.attachment-name")].find((a) => a.textContent === "e2e-notes.txt");
    const response = await fetch(link.href);
    return { disposition: response.headers.get("content-disposition"), body: await response.text() };
  });
  if (!notes.disposition?.startsWith("attachment") || notes.body !== "plain notes\n") problems.push(`text attachment download: ${JSON.stringify(notes)}`);
  await shot("04a-card-attachments");
  // A click on an image opens it in the overlay on top of the card, and Escape closes only the overlay.
  const cardPath = new URL(page.url()).pathname;
  await page.click(".attachment-row .attachment-thumb");
  await page.waitForSelector(".lightbox .lightbox-image");
  if (new URL(page.url()).pathname !== cardPath) problems.push("lightbox: opening an image left the card");
  await shot("04b-lightbox");
  await page.keyboard.press("Escape");
  await page.waitForSelector(".lightbox", { hidden: true });
  if (!(await page.$(".card-dialog"))) problems.push("lightbox: Escape closed the card as well");

  /** Drops a small text file on the textarea like the browser does (dragover on the dialog, dragover and drop on the field) and says whether the dialog's drop outline stayed. */
  const dropTextFile = (textareaSelector, filename) =>
    page.evaluate(
      (textareaSelector, filename) => {
        const textarea = document.querySelector(textareaSelector);
        const data = new DataTransfer();
        data.items.add(new File(["dropped\n"], filename, { type: "text/plain" }));
        const send = (target, type) => target.dispatchEvent(new DragEvent(type, { dataTransfer: data, bubbles: true, cancelable: true }));
        send(document.querySelector(".card-dialog-body"), "dragover");
        send(textarea, "dragover");
        send(textarea, "drop");
        return document.querySelector(".card-dialog-body").classList.contains("dragging-files");
      },
      textareaSelector,
      filename,
    );
  Object.assign(ctx, { dropTextFile, photoBase64, photoPath });
});

export const pasteImage = defineStep("paste-image", "pasting an image into the description attaches it and writes the reference", ["attachments"], async (ctx) => {
  const { page, photoBase64 } = ctx;
  await page.click(".description-view");
  await page.waitForSelector('.card-dialog textarea[aria-label="Description"]');
  await page.evaluate((base64) => {
    const textarea = document.querySelector('.card-dialog textarea[aria-label="Description"]');
    textarea.focus();
    textarea.setSelectionRange(textarea.value.length, textarea.value.length);
    const data = new DataTransfer();
    data.items.add(new File([Uint8Array.from(atob(base64), (c) => c.charCodeAt(0))], "pasted.png", { type: "image/png" }));
    textarea.dispatchEvent(new ClipboardEvent("paste", { clipboardData: data, bubbles: true, cancelable: true }));
  }, photoBase64);
  await page.waitForFunction(() => document.querySelector('.card-dialog textarea[aria-label="Description"]').value.includes("![pasted.png](/api/attachments/"));
});

export const dropOnDescription = defineStep("drop-on-description", "dropping a file on the description attaches it once and clears the drop outline", ["paste-image"], async (ctx) => {
  const { dropTextFile, page, problems } = ctx;
  if (await dropTextFile('.card-dialog textarea[aria-label="Description"]', "dropped-description.txt")) problems.push("the drop outline stays after dropping on the description");
  await page.waitForFunction(() => document.querySelector('.card-dialog textarea[aria-label="Description"]').value.includes("[dropped-description.txt](/api/attachments/"));
  await page.keyboard.down("Control");
  await page.keyboard.press("Enter");
  await page.keyboard.up("Control");
  await page.waitForSelector(".card-dialog .description-view img");
  await page.waitForFunction(() => document.querySelectorAll("a.attachment-name").length === 4);
});

export const commentFile = defineStep("comment-file", "a file attached to a comment is shown in the comment, not in the card's attachments, and goes with the comment", ["drop-on-description"], async (ctx) => {
  const { answerConfirm, clickText, dropTextFile, expectErrorsDuring, page, photoPath, problems, shot } = ctx;
  if (await dropTextFile('.card-dialog textarea[aria-label="Write a comment"]', "dropped-comment.txt")) problems.push("the drop outline stays after dropping on a comment box");
  await page.waitForFunction(() => document.querySelector('.card-dialog textarea[aria-label="Write a comment"]').value.includes("[dropped-comment.txt](/api/attachments/"));
  await (await page.$('input[aria-label="Attach files to the comment"]')).uploadFile(photoPath);
  await page.waitForFunction(() => document.querySelector('.card-dialog textarea[aria-label="Write a comment"]').value.includes("![e2e-photo.png](/api/attachments/"));
  // Without the reference in the text, the comment shows the file under its body.
  await page.focus('.card-dialog textarea[aria-label="Write a comment"]');
  await page.keyboard.down("Control");
  await page.keyboard.press("a");
  await page.keyboard.up("Control");
  await page.keyboard.type("Photo of the plan");
  await page.keyboard.down("Control");
  await page.keyboard.press("Enter");
  await page.keyboard.up("Control");
  await page.waitForSelector(".card-dialog .comment .comment-file img");
  const commentFileUrl = await page.$eval(".card-dialog .comment .comment-file img", (img) => img.src);
  if ((await page.$$("a.attachment-name")).length !== 4) problems.push("a comment's file is listed with the card's attachments");
  await shot("04b-comment-attachment");
  await clickText(".card-dialog .comment-actions button", "Delete");
  await answerConfirm("Delete comment");
  await page.waitForFunction(() => !document.querySelector(".card-dialog .comment .comment-file"));
  const fileStatus = await expectErrorsDuring(/404/, () => page.evaluate(async (url) => (await fetch(url)).status, commentFileUrl));
  if (fileStatus !== 404) problems.push(`the file of a deleted comment is still served: ${fileStatus}`);
});

export const cardFront = defineStep("card-front", "close the dialog and check the card front", ["comment-file"], async (ctx) => {
  const { page, problems, shot } = ctx;
  await page.keyboard.press("Escape");
  await page.waitForSelector(".card-dialog", { hidden: true });
  const front = await page.$eval(".card-front", (el) => el.textContent);
  if (!front.includes("1/2")) problems.push(`card front misses the checklist badge: "${front}"`);
  if (!front.includes("2")) problems.push(`card front misses the attachment count: "${front}"`);
  if (!(await page.$(".card-front .card-cover-image"))) problems.push("card front does not show the cover image");
  if (!(await page.$(".card-front .card-title .card-marker"))) problems.push("card front does not show the marker");
  await shot("05-board-with-badges");
});

export const search = defineStep("search", "search finds a card and opens it", ["card-front"], async (ctx) => {
  const { page, problems, shot } = ctx;
  await page.keyboard.press("/");
  await page.keyboard.type("write the SPEC");
  await page.waitForSelector(".card-picker-result");
  await shot("05a-search");
  await page.click(".card-picker-result");
  await page.waitForSelector(".card-dialog");
  if (!isCardAddress(page.url())) problems.push("search result did not open the card dialog");
  if (!(await page.$eval(".card-dialog-title", (el) => el.textContent)).includes("Write the spec")) problems.push("search opened the wrong card");
  await page.keyboard.press("Escape");
  await page.waitForSelector(".card-dialog", { hidden: true });
});

export const filterByLabel = defineStep("filter-by-label", "filter by label hides the other cards and survives a reload", ["card-front"], async (ctx) => {
  const { clickText, page, problems, shot } = ctx;
  const cardCount = async () => (await page.$$(".card-front")).length;
  await page.keyboard.press("f");
  await page.waitForSelector(".filter-panel");
  await page.click(".filter-panel fieldset:nth-of-type(1) .picker-row:nth-of-type(2) input");
  await page.waitForFunction(() => location.search.includes("labels="));
  await shot("05a2-filter-panel");
  await page.keyboard.press("Escape");
  if ((await cardCount()) !== 1) problems.push(`label filter should leave 1 card, found ${await cardCount()}`);
  if (!page.url().includes("labels=")) problems.push("filter is not in the URL");
  if (!(await page.$eval(".filter-status", (el) => el.textContent)).includes("1 card matches")) problems.push("filter status does not count the matches");
  await shot("05a3-filtered");
  await page.reload();
  await page.waitForSelector(".filter-status");
  await page.waitForSelector(".card-front");
  if ((await cardCount()) !== 1) problems.push("filter was lost on reload");
  await page.click(".card-front");
  await page.waitForSelector(".card-dialog");
  if (!page.url().includes("labels=")) problems.push("opening a card dropped the filter");
  await page.keyboard.press("Escape");
  await page.waitForSelector(".card-dialog", { hidden: true });
  if (!page.url().includes("labels=")) problems.push("closing a card dropped the filter");
  await clickText(".filter-status button", "Clear");
  await page.waitForSelector(".filter-status", { hidden: true });
  if ((await cardCount()) !== 3 || (await page.$(".filter-status"))) problems.push("clearing the filter did not bring the cards back");
  Object.assign(ctx, { cardCount });
});

export const cardContextMenu = defineStep("card-context-menu", "right click a card: label it, move it to another list, archive it", ["card-links"], async (ctx) => {
  const { api, apiSend, page, problems, settle, shot, waitForApi, waitForText } = ctx;
  const boardId = await boardIdOfPage(page, api);
  const lists = (await api(`/boards/${boardId}`)).lists;
  const created = await apiSend("POST", `/lists/${lists.find((list) => list.title === "To do").id}/cards`, { title: "Menu card" });
  await page.reload();
  const cardIn = (listTitle) => page.waitForFunction(
    (listTitle) => [...document.querySelectorAll(`.list[aria-label="${listTitle}"] .card-front`)].find((card) => card.textContent.includes("Menu card")),
    {},
    listTitle,
  );
  const itemNames = () => page.$$eval('.context-menu [role^="menuitem"]', (items) => items.map((item) => item.textContent.trim()));

  await (await waitForText(".card-front", "Menu card")).click({ button: "right" });
  await page.waitForSelector('.context-menu[role="menu"]');
  const names = await itemNames();
  if (names.join("|") !== "Assign members|Add labels|Link to card|Move to list|Archive") problems.push(`card menu items: ${names.join("|")}`);
  await settle();
  await shot("05b-card-menu-light");

  await page.click('.context-menu [role="menuitem"][data-submenu="labels"]');
  await page.waitForSelector('.context-menu [role="menuitemcheckbox"]');
  await settle();
  await shot("05b-card-menu-labels-light");
  // The same menu in the dark scheme (the account follows the system).
  await page.emulateMediaFeatures([{ name: "prefers-color-scheme", value: "dark" }]);
  await settle();
  await shot("05b-card-menu-labels-dark");
  await page.click('.context-menu [role="menuitem"][data-submenu="members"]');
  await page.waitForSelector('.context-menu [role="group"], .context-menu[aria-label="Assign members"]');
  await settle();
  await shot("05b-card-menu-members-dark");
  await page.emulateMediaFeatures([{ name: "prefers-color-scheme", value: "light" }]);
  await page.click('.context-menu [role="menuitem"][data-submenu="labels"]');
  await page.waitForSelector('.context-menu[aria-label="Add labels"]');

  const labelAdded = waitForApi("PUT", `/cards/${created.id}/labels/`);
  await page.click('.context-menu[aria-label="Add labels"] [role="menuitemcheckbox"]');
  await labelAdded;
  await page.waitForFunction(() => [...document.querySelectorAll(".card-front")].some((card) => card.textContent.includes("Menu card") && card.querySelector(".label-chip")));
  if (!(await page.$('.context-menu[aria-label="Add labels"] [aria-checked="true"]'))) problems.push("the label is not checked in the open menu");

  await page.keyboard.press("Escape");
  await page.waitForSelector('.context-menu[aria-label="Add labels"]', { hidden: true });
  if (!(await page.$(".context-menu"))) problems.push("Escape in a submenu closed the whole menu");
  await page.keyboard.press("Escape");
  await page.waitForSelector(".context-menu", { hidden: true });
  const focusedTitle = await page.evaluate(() => document.activeElement.textContent);
  if (!focusedTitle.includes("Menu card")) problems.push("focus did not return to the card after closing the menu");

  await page.keyboard.press("ContextMenu");
  await page.waitForSelector('.context-menu[role="menu"]');
  await page.click('.context-menu [role="menuitem"][data-submenu="move"]');
  await page.waitForSelector('.context-menu[aria-label="Move to list"]');
  const targets = await itemNames();
  if (targets.includes("To do")) problems.push("the move submenu offers the list the card is in");
  const moved = waitForApi("POST", `/cards/${created.id}/move`);
  await waitForText('.context-menu[aria-label="Move to list"] [role="menuitem"]', "Doing").then((item) => item.click());
  await moved;
  await cardIn("Doing");

  await (await waitForText(".card-front", "Menu card")).click({ button: "right" });
  await page.waitForSelector('.context-menu[role="menu"]');
  const archived = waitForApi("PATCH", `/cards/${created.id}`);
  await waitForText('.context-menu [role="menuitem"]', "Archive").then((item) => item.click());
  await archived;
  await waitUntil(async () => !(await page.evaluate(() => [...document.querySelectorAll(".card-front")].some((card) => card.textContent.includes("Menu card")))));
  const card = await api(`/cards/${created.id}`);
  if (!card.archived || card.labels.length !== 1) problems.push("the archived card lost its label or is not archived");
  // The later steps count the cards of the board.
  await apiSend("DELETE", `/cards/${created.id}`);
});

export const cardLinks = defineStep("card-links", "card links: a blocker marks the blocked card until it is in a Done list", ["filter-by-label"], async (ctx) => {
  const { api, cardCount, clickText, drag, page, problems, shot } = ctx;
  const boardId = await boardIdOfPage(page, api);
  const cardFrontWithTitle = async (title) => {
    const handle = await page.evaluateHandle((title) => [...document.querySelectorAll(".card-front")].find((card) => card.textContent.includes(title)), title);
    return handle.asElement();
  };
  const hasBlockedBadge = (title) =>
    page.evaluate((title) => [...document.querySelectorAll(".card-front")].find((card) => card.textContent.includes(title))?.querySelector(".badge.blocked") != null, title);
  await (await cardFrontWithTitle("Build the thing")).click();
  await page.waitForSelector(".card-dialog");
  await clickText(".card-links button", "Add link");
  await page.waitForSelector(".add-link select option");
  const blocksOption = await page.$$eval(".add-link select option", (options) => options.find((option) => option.textContent === "blocks")?.value);
  await page.select(".add-link select", blocksOption);
  await page.type(".add-link input", "Ship it");
  await page.waitForSelector(".card-picker-result");
  await page.click(".card-picker-result");
  await page.waitForSelector(".link-row");
  const linkGroup = await page.$eval(".link-group", (el) => el.textContent);
  if (!linkGroup.includes("blocks") || !linkGroup.includes("Ship it")) problems.push(`links: the linked card section is wrong: "${linkGroup}"`);
  await shot("05g-card-links-light");
  await page.keyboard.press("Escape");
  await page.waitForSelector(".card-dialog", { hidden: true });
  await page.waitForSelector(".card-front .badge.blocked", { timeout: 5000 }).catch(() => {}); // the check below reports it
  if (!(await hasBlockedBadge("Ship it"))) problems.push("links: the blocked card has no Blocked badge");
  if (await hasBlockedBadge("Build the thing")) problems.push("links: the blocker shows a Blocked badge");
  await shot("05h-blocked-badge");
  await page.keyboard.press("f");
  await page.waitForSelector(".filter-panel");
  await clickText(".filter-panel .picker-row", "Blocked by another card");
  await page.waitForFunction(() => document.querySelectorAll(".card-front").length === 1, { timeout: 5000 }).catch(() => {}); // the check below reports it
  if ((await cardCount()) !== 1) problems.push(`links: the blocked filter should leave 1 card, found ${await cardCount()}`);
  await page.keyboard.press("Escape");
  await clickText(".filter-status button", "Clear");
  await page.waitForSelector(".filter-status", { hidden: true });

  await page.click(".list-slot:nth-child(3) .icon-button");
  await clickText(".popover .menu-item", "Mark as Done list");
  await page.waitForSelector(".list-done-mark", { timeout: 5000 }).catch(() => {}); // the check below reports it
  if (!(await page.$(".list-done-mark"))) problems.push("links: the Done list has no marker");
  await drag(await cardFrontWithTitle("Build the thing"), (await page.$$(".list-cards"))[2]);
  await page.waitForSelector(".card-front .badge.blocked", { hidden: true, timeout: 5000 }).catch(() => {}); // the check below reports it
  if (await hasBlockedBadge("Ship it")) problems.push("links: the Blocked badge stays after the blocker moved to a Done list");
  Object.assign(ctx, { boardId, cardFrontWithTitle });
});
