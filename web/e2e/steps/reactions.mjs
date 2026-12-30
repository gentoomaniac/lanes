// Steps of the emoji reactions on cards, comments and chat messages.
import { baseUrl, isCardAddress } from "../lib.mjs";
import { defineStep } from "../runner.mjs";

export const reactions = defineStep("reactions", "reactions: a card, a comment and a chat message; chips toggle, the second user sees them live", ["chat-typing", "live-updates"], async (ctx) => {
  const { api, apiSend, boardId, closeChat, lists, openChat, otherPage, page, problems, settle, shot, shotsDir, switchViewport } = ctx;
  const reactCard = await apiSend("POST", `/lists/${lists[0].id}/cards`, { title: "React to me" });
  await apiSend("POST", `/cards/${reactCard.id}/comments`, { body: "A comment to react to" });
  const cardUrl = `${baseUrl}/b/${boardId}/c/${reactCard.id}`;
  // A bare waitForFunction timeout says only "Waiting failed"; name the user and the chip instead.
  const waitFor = async (target, description, wait) => {
    try {
      await wait;
    } catch (problem) {
      throw new Error(`${target === page ? "first" : "second"} user: waiting for ${description} failed: ${problem.message}`, { cause: problem });
    }
  };
  const chip = (target, scope, text) =>
    waitFor(
      target,
      `the chip "${text}" in ${scope}`,
      target.waitForFunction(
        (scope, text) => [...document.querySelectorAll(`${scope} .reaction-chip`)].some((chip) => chip.textContent.replace(/\s+/g, " ").trim() === text),
        { timeout: 5000 },
        scope,
        text,
      ),
    );
  const noChip = (target, scope) =>
    waitFor(target, `no chip in ${scope}`, target.waitForFunction((scope) => !document.querySelector(`${scope} .reaction-chip`), { timeout: 5000 }, scope));
  const pickEmoji = async (target, scope, name) => {
    await target.click(`${scope} .reaction-add`);
    await target.waitForSelector(".emoji-picker");
    await target.click(`.emoji-curated [aria-label="${name}"]`);
    await target.waitForSelector(".emoji-picker", { hidden: true });
  };
  const onCard = ".card-main > .reaction-bar";
  const onComment = ".comment .reaction-bar";
  await page.goto(cardUrl);
  await page.waitForSelector(".card-dialog .comment");
  await otherPage.goto(cardUrl);
  await otherPage.waitForSelector(".card-dialog .comment");

  // The card: the first user reacts, the second sees it live and joins, the first takes theirs back.
  await page.click(`${onCard} .reaction-add`);
  await page.waitForSelector(".emoji-picker .emoji-list section");
  await shot("15-reaction-picker-light");
  await page.click(".emoji-picker .emoji-curated button");
  await chip(page, onCard, "👍 1");
  await chip(otherPage, onCard, "👍 1");
  if (await otherPage.$(`${onCard} .reaction-chip.mine`)) problems.push("reactions: the second user sees the first one's chip as theirs");
  await otherPage.click(`${onCard} .reaction-chip`);
  await chip(otherPage, onCard, "👍 2");
  await chip(page, onCard, "👍 2");
  const who = await page.$eval(`${onCard} .reaction-chip`, (el) => el.title);
  if (!who.includes("Erin E2E") || !who.includes("Olive Observer")) problems.push(`reactions: the chip does not say who reacted ("${who}")`);
  await page.click(`${onCard} .reaction-chip`);
  await chip(page, onCard, "👍 1");
  await chip(otherPage, onCard, "👍 1");
  await otherPage.click(`${onCard} .reaction-chip`);
  await noChip(page, onCard);
  await noChip(otherPage, onCard);

  // A comment: the picker searches the names of all emoji.
  await page.hover(".comment");
  await page.click(`${onComment} .reaction-add`);
  await page.waitForSelector(".emoji-picker .emoji-list section");
  await page.type('.emoji-picker input[type="search"]', "party");
  await page.waitForSelector(".emoji-picker .emoji-grid .emoji-button");
  await page.click('.emoji-picker .emoji-grid [aria-label="party popper"]');
  await chip(page, onComment, "🎉 1");
  await chip(otherPage, onComment, "🎉 1");
  await page.click(`${onComment} .reaction-chip`);
  await noChip(page, onComment);
  await noChip(otherPage, onComment);
  await pickEmoji(page, onComment, "party popper");
  await chip(otherPage, onComment, "🎉 1");
  await pickEmoji(page, onCard, "red heart");
  await chip(otherPage, onCard, "❤️ 1");
  await settle();
  await shot("16-reactions-card-light");
  await switchViewport({ width: 390, height: 780, isMobile: true, hasTouch: true });
  await page.waitForSelector(".card-dialog .comment");
  await settle();
  await shot("17-reactions-card-phone");
  await switchViewport({ width: 1280, height: 800 });
  await page.waitForSelector(".card-dialog .comment");
  await page.emulateMediaFeatures([{ name: "prefers-color-scheme", value: "dark" }]);
  await settle();
  await shot("18-reactions-card-dark");
  await page.click(`${onCard} .reaction-add`);
  await page.waitForSelector(".emoji-picker .emoji-list section");
  await shot("19-reaction-picker-dark");
  await page.keyboard.press("Escape");
  await page.emulateMediaFeatures([]);
  await page.keyboard.press("Escape");
  await page.waitForSelector(".card-dialog", { hidden: true });
  await otherPage.keyboard.press("Escape");
  await otherPage.waitForSelector(".card-dialog", { hidden: true });

  // The board's card shows the card's chips and adds a reaction from its "+", without opening the card.
  const onTile = ".card-front .reaction-bar";
  const reactTile = () => page.evaluateHandle(() => [...document.querySelectorAll(".card-front")].find((el) => el.textContent.includes("React to me")));
  await chip(page, onTile, "❤️ 1");
  await chip(otherPage, onTile, "❤️ 1");
  const tile = (await reactTile()).asElement();
  await tile.hover();
  await (await tile.$('[aria-label="Add reaction"]')).click();
  await page.waitForSelector(".emoji-picker .emoji-list section");
  await page.click('.emoji-curated [aria-label="thumbs up"]');
  await page.waitForSelector(".emoji-picker", { hidden: true });
  await chip(page, onTile, "👍 1");
  await chip(otherPage, onTile, "👍 1");
  if ((await page.$(".card-dialog")) || isCardAddress(page.url())) problems.push("board reactions: adding a reaction from the card on the board opened the card");
  const label = await tile.$eval(".reaction-chip.mine", (el) => el.getAttribute("aria-label"));
  if (!label.startsWith("React with ") || !label.endsWith("1 person, including you")) problems.push(`board reactions: unexpected chip label "${label}"`);
  await tile.hover();
  await shot("21-board-reactions-light");
  // On a phone (hover: none) the "+" is always there and must not cover the title, cover or labels.
  const richCard = await apiSend("POST", `/lists/${lists[0].id}/cards`, { title: "A rather long title that wraps onto a second and a third line on a phone screen" });
  await apiSend("PATCH", `/cards/${richCard.id}`, { cover_color: "green" });
  const [firstLabel] = (await api(`/boards/${boardId}`)).labels;
  if (firstLabel) await apiSend("PUT", `/cards/${richCard.id}/labels/${firstLabel.id}`, {});
  await closeChat(page);
  await page.setViewport({ width: 390, height: 780, isMobile: true, hasTouch: true });
  await page.reload();
  await page.waitForSelector(".card-front .reaction-add");
  await chip(page, onTile, "❤️ 1");
  await page.screenshot({ path: `${shotsDir}/21b-board-reactions-phone.png` });
  await page.setViewport({ width: 1280, height: 800 });
  await page.reload();
  await page.waitForSelector(".card-front");
  await openChat(page);
  for (const emojiName of ["👍 1", "❤️ 1"]) {
    const toggled = await page.evaluateHandle((text) => [...document.querySelectorAll(".card-front .reaction-chip")].find((el) => el.textContent.replace(/\s+/g, " ").trim() === text), emojiName);
    await toggled.asElement().click();
  }
  await noChip(page, onTile);
  await noChip(otherPage, onTile);
  if ((await page.$(".card-dialog")) || isCardAddress(page.url())) problems.push("board reactions: a chip on the card on the board opened the card");

  // A chat message: the first user reacts to the first message, the second sees and removes it.
  const onMessage = ".chat-message .reaction-bar";
  await openChat(page);
  await openChat(otherPage);
  await page.waitForSelector(".chat-message");
  await page.hover(".chat-message");
  await pickEmoji(page, onMessage, "thumbs up");
  await chip(page, onMessage, "👍 1");
  await chip(otherPage, onMessage, "👍 1");
  await otherPage.click(`${onMessage} .reaction-chip`);
  await chip(otherPage, onMessage, "👍 2");
  await chip(page, onMessage, "👍 2");
  await shot("20-reactions-chat");
  await page.click(`${onMessage} .reaction-chip`);
  // One after the other: the second removal starts from the state the first one left on both pages.
  await chip(page, onMessage, "👍 1");
  await chip(otherPage, onMessage, "👍 1");
  await otherPage.click(`${onMessage} .reaction-chip`);
  await noChip(page, onMessage);
  await noChip(otherPage, onMessage);
  await closeChat(otherPage);
});
