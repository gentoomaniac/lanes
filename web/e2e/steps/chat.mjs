// Steps of the chat panel: messages, hidden cards, images and the typing notice.
import { writeFileSync } from "node:fs";
import { defineStep } from "../runner.mjs";

export const chat = defineStep("chat", "chat: two users talk in the board channel", ["second-user"], async (ctx) => {
  const { api, apiSend, boardId, otherPage, page, problems, shot, shotsDir } = ctx;
  const members = (await api(`/boards/${boardId}`)).members;
  const observer = members.find((member) => member.name === "Olive Observer");
  await apiSend("PATCH", `/boards/${boardId}/members/${observer.user_id}`, { role: "editor" });
  const openChat = async (target) => {
    if (!(await target.$(".chat-panel:not([hidden])"))) await target.click(".chat-rail-button");
    await target.waitForSelector(".chat-panel:not([hidden]) .chat-editor");
  };
  const closeChat = async (target) => {
    await target.click('.chat-panel [aria-label="Close chat"]');
    await target.waitForSelector(".chat-panel", { hidden: true });
  };
  const send = async (target, typeSteps) => {
    await target.click(".chat-editor");
    await target.waitForFunction(() => document.activeElement?.closest(".chat-editor"));
    for (const text of typeSteps) await target.keyboard.type(text);
    // The composer is replaced when the view switches (to a thread); what was typed into the old one would be lost.
    await target.waitForFunction((typed) => document.querySelector(".chat-editor")?.textContent.includes(typed), {}, typeSteps.join(""));
    await target.keyboard.press("Enter");
  };
  await otherPage.reload();
  await otherPage.waitForSelector(".board-page");
  await openChat(page);
  const boardWidthWithChat = await page.$eval(".board-page", (el) => el.getBoundingClientRect().width);
  if (boardWidthWithChat > 1280 - 360 - 44 + 1) problems.push(`chat: the panel does not push the board aside (${boardWidthWithChat}px wide)`);
  const channelTitle = await page.$eval(".chat-header h2", (el) => el.textContent);
  if (!channelTitle.includes("Sprint board")) problems.push(`chat: the board's channel is not preselected ("${channelTitle}")`);

  await page.click(".chat-editor");
  await page.keyboard.type("hey @Oli");
  await page.waitForSelector(".chat-picker .member-picker-result");
  await page.keyboard.press("Enter");
  await page.keyboard.type("see #ship");
  await page.waitForSelector(".chat-picker .card-picker-result");
  await page.click(".chat-picker .card-picker-result");
  await page.keyboard.type("please");
  await shot("11-chat-composer");
  await page.keyboard.press("Enter");
  await page.waitForSelector(".chat-message .chat-chip-card");

  try {
    await otherPage.waitForFunction(() => document.querySelector(".chat-rail .chat-badge.mention")?.textContent === "1", { timeout: 5000 });
  } catch {
    problems.push("chat: the second user got no unread badge for the mention");
  }
  await openChat(otherPage);
  await otherPage.waitForSelector(".chat-message .chat-chip-card");
  await otherPage.waitForSelector(".chat-rail .chat-badge", { hidden: true, timeout: 5000 }).catch(() => {}); // the check below reports it
  if (await otherPage.$(".chat-rail .chat-badge")) problems.push("chat: the badge stays after reading the channel");
  const received = await otherPage.$eval(".chat-message", (el) => el.textContent);
  if (!received.includes("@Olive Observer") || !received.includes("#SB-3")) problems.push(`chat: message text is wrong: "${received}"`);
  await otherPage.screenshot({ path: `${shotsDir}/12-chat-other.png` });

  await otherPage.click(".chat-chip-card");
  await otherPage.waitForSelector(".card-dialog");
  if (!(await otherPage.$eval(".card-dialog-title", (el) => el.textContent)).includes("Ship it")) problems.push("chat: the card chip opened the wrong card");
  await otherPage.keyboard.press("Escape");
  await otherPage.waitForSelector(".card-dialog", { hidden: true });

  await otherPage.hover(".chat-message");
  await otherPage.click('.chat-message [aria-label="Reply in thread"]');
  await otherPage.waitForSelector(".chat-header h2 small");
  await otherPage.waitForSelector(".chat-editor");
  await send(otherPage, ["on it"]);
  await otherPage.waitForSelector(".chat-message + .chat-message");
  try {
    await page.waitForFunction(() => document.querySelector(".chat-thread-link")?.textContent.includes("1 reply"), { timeout: 5000 });
  } catch {
    problems.push("chat: the first user did not see the thread reply live");
  }
  await page.click(".chat-thread-link");
  await page.waitForSelector(".chat-message + .chat-message");
  await shot("13-chat-thread");
  await page.click('.chat-panel [aria-label="Back"]');
  await page.waitForSelector(".chat-thread-link");

  await page.hover(".chat-message");
  await page.click('.chat-message [aria-label="Edit message"]');
  await page.waitForSelector(".chat-message .chat-editor");
  await page.keyboard.type(" edited");
  await page.keyboard.press("Enter");
  await page.waitForFunction(() => document.querySelector(".chat-message-edited"));
  Object.assign(ctx, { closeChat, openChat });
});

export const chatHiddenCard = defineStep("chat-hidden-card", "chat: a hidden card shows as a placeholder", ["chat"], async (ctx) => {
  const { api, apiSend, otherPage, problems, shotsDir } = ctx;
  await otherPage.click('.chat-panel [aria-label="Back"]');
  const secret = await apiSend("POST", "/boards", { title: "Private notes", visibility: "members" });
  const secretLists = await apiSend("POST", `/boards/${secret.id}/lists`, { title: "Notes" });
  const secretCard = await apiSend("POST", `/lists/${secretLists.id}/cards`, { title: "Salary talk" });
  const channels = await api("/chat/channels");
  const sprintChannel = channels.find((channel) => channel.name === "Sprint board");
  await apiSend("POST", `/chat/channels/${sprintChannel.id}/messages`, { body: `secret: #card:${secretCard.id}` });
  await otherPage.waitForFunction(() => document.body.textContent.includes("#hidden card"), { timeout: 5000 });
  if ((await otherPage.content()).includes("Salary talk")) problems.push("chat: the title of a hidden card reached the second user");
  await otherPage.screenshot({ path: `${shotsDir}/14-chat-hidden-card.png` });
  Object.assign(ctx, { secret, sprintChannel });
});

export const chatImage = defineStep("chat-image", "chat: an image uploaded from the composer shows as a thumbnail for both users", ["chat-hidden-card"], async (ctx) => {
  const { otherPage, page, photoPath, problems, shot, shotsDir } = ctx;
  await (await page.$('.chat-composer input[aria-label="Upload files"]')).uploadFile(photoPath);
  await page.waitForSelector(".chat-composer-files .chat-file-preview");
  // A long name must be cut short in the narrow panel (the panel is as narrow as a phone screen).
  const longNamePath = `${shotsDir}/${"a-very-long-file-name-".repeat(6)}.txt`;
  writeFileSync(longNamePath, "long\n");
  await (await page.$('.chat-composer input[aria-label="Upload files"]')).uploadFile(longNamePath);
  await page.waitForSelector(".chat-composer-files li:nth-child(2):not(.is-uploading)");
  await page.click(".chat-editor");
  await page.keyboard.type("a screenshot");
  await page.keyboard.press("Enter");
  const thumbnailLoaded = (target) =>
    target.waitForFunction(() => [...document.querySelectorAll(".chat-thumbnail")].some((img) => img.naturalWidth === 320), { timeout: 5000 });
  try {
    await thumbnailLoaded(page);
    await thumbnailLoaded(otherPage);
  } catch {
    problems.push("chat: the uploaded image is not shown as a thumbnail for both users");
  }
  if (await page.$(".chat-composer-files")) problems.push("chat: the sent file stays in the composer");
  if (await page.$eval(".chat-panel", (el) => el.scrollWidth > el.clientWidth)) problems.push("chat: a long file name makes the panel scroll sideways");
  await shot("14b-chat-image");
});

export const chatTyping = defineStep("chat-typing", "chat: typing shows to the other user and goes away again", ["chat-image"], async (ctx) => {
  const { closeChat, otherPage, page, problems, shot } = ctx;
  await otherPage.click(".chat-editor");
  await otherPage.keyboard.type("hold on, I am wri");
  try {
    await page.waitForFunction(() => document.querySelector(".chat-typing")?.textContent === "Olive Observer is typing…", { timeout: 5000 });
    await shot("14c-chat-typing");
    await page.waitForFunction(() => document.querySelector(".chat-typing")?.textContent === "", { timeout: 10000 });
  } catch {
    problems.push("chat: the typing notice did not show or did not go away");
  }
  if ((await otherPage.$eval(".chat-typing", (el) => el.textContent)) !== "") problems.push("chat: the typer sees their own typing notice");
  await closeChat(otherPage);
});

export const chatHistoryRace = defineStep("chat-history-race", "chat: a message that arrives while the history is loading is still there when it lands", ["chat-typing"], async (ctx) => {
  const { apiSend, closeChat, openChat, otherPage, problems, sprintChannel } = ctx;
  const historyPath = `/api/chat/channels/${sprintChannel.id}/messages`;
  // The server answers the history at once, but the page gets the answer only once released:
  // like a slow network after the server has read the messages.
  await otherPage.evaluate((path) => {
    const realFetch = window.fetch;
    const released = new Promise((resolve) => (window.releaseHistory = resolve));
    window.messageReads = 0;
    window.fetch = async (input, init) => {
      const pathname = new URL(typeof input === "string" ? input : input.url, location.href).pathname;
      const response = await realFetch(input, init);
      if (pathname === path) {
        window.historyServed = true;
        await released;
      }
      else if (pathname.startsWith("/api/chat/messages/")) window.messageReads++;
      return response;
    };
  }, historyPath);
  await otherPage.click(".chat-rail-button");
  await otherPage.waitForSelector(".chat-panel:not([hidden])");
  await otherPage.waitForFunction(() => window.historyServed);
  const sent = await apiSend("POST", `/chat/channels/${sprintChannel.id}/messages`, { body: "sent while loading" });
  try {
    await otherPage.waitForFunction(() => window.messageReads > 0, { timeout: 5000 });
    await otherPage.evaluate(() => window.releaseHistory());
    await openChat(otherPage);
    await otherPage.waitForFunction((body) => document.body.textContent.includes(body), { timeout: 5000 }, sent.body);
  } catch {
    problems.push("chat: a message that arrived while the history was loading is missing when it landed");
  }
  await otherPage.evaluate(() => window.releaseHistory());
  await closeChat(otherPage);
});
