// Steps of the notification bell, the notifications page and the browser notifications.
import { defineStep } from "../runner.mjs";

export const notifications = defineStep("notifications", "notifications: a watched card, the live bell, the panel and clicking through", ["reactions"], async (ctx) => {
  const { api, apiSend, boardId, otherPage, problems, shotsDir } = ctx;
  const readBadge = () => otherPage.evaluate(() => document.querySelector(".bell-badge")?.textContent ?? "");
  const waitForBadge = (text) =>
    otherPage.waitForFunction((expected) => (document.querySelector(".bell-badge")?.textContent ?? "") === expected, { timeout: 5000 }, text);
  // What the earlier steps caused (added to the board, the chat mention) is not under test.
  await apiSend("POST", "/notifications/read-all", {}, otherPage);
  await otherPage.reload();
  await otherPage.waitForSelector(".board-page");
  if (await readBadge()) problems.push(`notifications: unread badge "${await readBadge()}" after read-all`);

  const watchedCard = (await api(`/boards/${boardId}`)).cards.find((card) => card.title === "Ship it");
  const openedFront = await otherPage.waitForFunction(() => [...document.querySelectorAll(".card-front")].find((el) => el.textContent.includes("Ship it")));
  await openedFront.asElement().click();
  await otherPage.waitForSelector(".card-dialog");
  await otherPage.evaluate(() => [...document.querySelectorAll(".card-quick-actions .button")].find((el) => el.textContent.includes("Watch"))?.click());
  await otherPage.waitForFunction(() => [...document.querySelectorAll(".card-quick-actions .button")].some((el) => el.textContent.includes("Watching")), { timeout: 5000 });
  await otherPage.keyboard.press("Escape");
  await otherPage.waitForSelector(".card-dialog", { hidden: true });
  if (!(await otherPage.$('.card-front [title="You are watching this card"]'))) problems.push("notifications: no eye badge on the watched card");

  await apiSend("POST", `/cards/${watchedCard.id}/comments`, { body: "Is this ready to ship?" });
  try {
    await waitForBadge("1");
  } catch {
    problems.push(`notifications: the bell did not show 1 live (it shows "${await readBadge()}")`);
  }
  await otherPage.click(".bell-button");
  await otherPage.waitForSelector(".notification-entry.unread");
  const entryText = await otherPage.$eval(".notification-entry", (el) => el.textContent);
  if (!entryText.includes("Erin E2E") || !entryText.includes("commented on") || !entryText.includes("Ship it") || !entryText.includes("Sprint board")) {
    problems.push(`notifications: the entry reads "${entryText}"`);
  }
  await otherPage.screenshot({ path: `${shotsDir}/15-notifications-light.png` });
  await otherPage.click(".notification-main");
  await otherPage.waitForSelector(".card-dialog");
  // The address becomes the number form once the board is loaded.
  await otherPage.waitForFunction((number) => location.pathname.endsWith(`/${number}`), { timeout: 5000 }, watchedCard.number).catch(() => {}); // the check below reports it
  if (!otherPage.url().endsWith(`/${watchedCard.number}`)) problems.push(`notifications: clicking an entry went to ${otherPage.url()}`);
  try {
    await waitForBadge("");
  } catch {
    problems.push(`notifications: the badge stays after clicking through ("${await readBadge()}")`);
  }
  await otherPage.keyboard.press("Escape");
  await otherPage.waitForSelector(".card-dialog", { hidden: true });

  await otherPage.click(".bell-button");
  await otherPage.waitForSelector(".notification-empty");
  await otherPage.screenshot({ path: `${shotsDir}/15b-notifications-empty-light.png` });
  await otherPage.keyboard.press("Escape");

  // Dark and phone layout with a read and an unread entry.
  await apiSend("PATCH", "/me", { theme: "dark" }, otherPage);
  await otherPage.reload();
  await otherPage.waitForSelector(".board-page");
  await apiSend("POST", `/cards/${watchedCard.id}/comments`, { body: "Second thoughts" });
  await waitForBadge("1");
  await otherPage.click(".bell-button");
  await otherPage.waitForSelector(".notification-entry.unread");
  await otherPage.click(".notification-header .icon-button");
  await otherPage.waitForSelector(".notification-menu");
  await otherPage.screenshot({ path: `${shotsDir}/15c-notifications-dark.png` });
  await otherPage.click(".notification-header .icon-button");
  await otherPage.click(".notification-header input");
  await otherPage.waitForSelector(".notification-entry:not(.unread)");
  await otherPage.setViewport({ width: 390, height: 780, isMobile: true, hasTouch: true });
  // Emulating a phone reloads the page.
  await otherPage.waitForSelector(".board-page");
  await otherPage.click(".bell-button");
  await otherPage.click(".notification-header input");
  await otherPage.waitForSelector(".notification-entry:not(.unread)");
  const panelWidth = await otherPage.$eval(".notification-panel", (el) => el.getBoundingClientRect().width);
  if (panelWidth < 390 - 40) problems.push(`notifications: the panel is ${panelWidth}px wide on a phone`);
  await otherPage.screenshot({ path: `${shotsDir}/15d-notifications-phone-dark.png` });
  await otherPage.setViewport({ width: 1280, height: 800 });
  await apiSend("PATCH", "/me", { theme: "system" }, otherPage);
  Object.assign(ctx, { waitForBadge, watchedCard });
});

export const notificationsPage = defineStep("notifications-page", "notifications page: grouped by day, filtered, live, read one by one, linked from the bell", ["notifications", "chat-hidden-card"], async (ctx) => {
  const { apiSend, otherPage, problems, shotsDir, sprintChannel, waitForBadge, watchedCard } = ctx;
  const notificationsReturnUrl = otherPage.url();
  const unreadOnServer = () => otherPage.evaluate(async () => (await (await fetch("/api/notifications/unread-count")).json()).unread);
  const entryCount = (selector = "") => otherPage.$$eval(`.notifications-day .notification-entry${selector}`, (entries) => entries.length);
  const waitForEntries = (selector, count) =>
    otherPage.waitForFunction((selector, count) => document.querySelectorAll(`.notifications-day .notification-entry${selector}`).length === count, { timeout: 5000 }, selector, count);
  const pickGroup = (label) =>
    otherPage.evaluate((label) => [...document.querySelectorAll(".notifications-filters button")].find((el) => el.textContent === label)?.click(), label);

  await otherPage.click(".bell-button");
  await otherPage.waitForSelector(".notification-panel");
  await otherPage.evaluate(() => [...document.querySelectorAll(".notification-panel a")].find((el) => el.textContent === "View all")?.click());
  await otherPage.waitForSelector(".notifications-page .notifications-day .notification-entry");
  if (new URL(otherPage.url()).pathname !== "/settings/notifications") problems.push(`notifications page: "View all" went to ${otherPage.url()}`);
  if ((await otherPage.$eval(".notifications-day h2", (el) => el.textContent)) !== "Today") problems.push("notifications page: the newest day is not called Today");
  if ((await entryCount()) < 2 || (await entryCount(".unread")) !== 1) problems.push(`notifications page: ${await entryCount()} entries, ${await entryCount(".unread")} unread, expected the two comments with one unread`);
  await otherPage.screenshot({ path: `${shotsDir}/15e-notifications-page.png` });

  await pickGroup("Chat");
  await otherPage.waitForFunction(() => document.querySelector(".notifications-page")?.textContent.includes("Nothing here yet"), { timeout: 5000 });
  if (!(await otherPage.$eval(".notifications-page", (el) => el.textContent.includes("90 days")))) problems.push("notifications page: the empty state does not mention the 90 days");
  await pickGroup("Watched cards");
  await waitForEntries("", 2);
  await pickGroup("All");
  await otherPage.click(".notifications-toolbar input");
  await waitForEntries("", 1);
  await otherPage.click(".notifications-toolbar input");
  await waitForEntries("", 4);

  // A new notification arrives live; reading it one by one leaves the bell with the one unread entry the next step expects.
  await apiSend("POST", `/cards/${watchedCard.id}/comments`, { body: "Seen on the page" });
  await waitForEntries(".unread", 2);
  await otherPage.click(".notifications-day .notification-entry .icon-button");
  await waitForEntries(".unread", 1);
  await waitForBadge("1");
  if ((await unreadOnServer()) !== 1) problems.push("notifications page: marking one entry read did not reach the server");

  // A chat message reaches someone who asked for all of them, live, and is found under Chat.
  await apiSend("PATCH", "/me/notification-settings", { browser_chat_messages: true }, otherPage);
  await apiSend("POST", `/chat/channels/${sprintChannel.id}/messages`, { body: "Standup in five" });
  await waitForEntries(".unread", 2);
  await pickGroup("Chat");
  await waitForEntries("", 1);
  const chatEntry = await otherPage.$eval(".notifications-day .notification-entry", (el) => el.textContent);
  if (!chatEntry.includes("wrote in the chat of") || !chatEntry.includes("Standup in five")) problems.push(`notifications page: the chat entry reads "${chatEntry}"`);
  // Reading the channel in the chat (panel open) reads its notifications: the row and the badge follow.
  await waitForBadge("2");
  if (!(await otherPage.$(".chat-panel:not([hidden])"))) await otherPage.click(".chat-rail-button");
  await otherPage.waitForSelector(".chat-panel:not([hidden])");
  await otherPage.evaluate(() => [...document.querySelectorAll(".chat-channel")].find((el) => el.textContent.includes("Sprint board"))?.click());
  await waitForEntries(".unread", 0);
  await waitForBadge("1");
  await otherPage.click('.chat-panel [aria-label="Close chat"]');
  await apiSend("PATCH", "/me/notification-settings", { browser_chat_messages: false }, otherPage);
  await pickGroup("All");
  await waitForBadge("1");

  await otherPage.setViewport({ width: 390, height: 780, isMobile: true, hasTouch: true });
  await otherPage.waitForSelector(".notifications-page .notification-entry");
  const overflow = await otherPage.evaluate(() => document.documentElement.scrollWidth - window.innerWidth);
  if (overflow > 0) problems.push(`notifications page: scrolls sideways on a phone (${overflow}px)`);
  await otherPage.screenshot({ path: `${shotsDir}/15f-notifications-page-phone.png` });
  await otherPage.setViewport({ width: 1280, height: 800 });
  await otherPage.goto(notificationsReturnUrl);
  await otherPage.waitForSelector(".board-page");
});

export const browserNotifications = defineStep("browser-notifications", "browser notifications: off until enabled, one tab shows them, another takes over", ["notifications-page"], async (ctx) => {
  const { apiSend, other, otherPage, problems, waitForBadge, watchedCard } = ctx;
  // Headless Chrome shows no system notifications; a stand-in records them. The browser context
  // is a secure one (127.0.0.1), so the app takes it for the real thing.
  const stubNotification = () => {
    window.__shown = [];
    window.Notification = class {
      static permission = "granted";
      static requestPermission = async () => "granted";
      constructor(title, options) {
        this.title = title;
        this.body = options.body;
        window.__shown.push(this);
      }
      close() {}
    };
  };
  const shownCount = (tab) => tab.evaluate(() => window.__shown.length);
  const commentOnWatched = (text) => apiSend("POST", `/cards/${watchedCard.id}/comments`, { body: text });
  await otherPage.evaluateOnNewDocument(stubNotification);
  await otherPage.reload();
  await otherPage.waitForSelector(".board-page");
  await commentOnWatched("Off by default");
  await waitForBadge("2");
  if ((await shownCount(otherPage)) !== 0) problems.push("browser notifications: shown although the user never turned them on");

  await apiSend("PATCH", "/me/notification-settings", { browser_notifications: true, browser_only_hidden: false }, otherPage);
  await otherPage.reload();
  await otherPage.waitForSelector(".board-page");
  const secondTab = await other.newPage();
  await secondTab.evaluateOnNewDocument(stubNotification);
  await secondTab.goto(otherPage.url());
  await secondTab.waitForSelector(".board-page");
  // The tabs load the settings and queue for the lock after the page is up.
  await new Promise((resolve) => setTimeout(resolve, 1000));
  await commentOnWatched("Shown once");
  // Which tab leads depends on who got the lock first. A tab behind another is not painted, so
  // the waits poll by time, not per animation frame.
  const tabsOfOther = [otherPage, secondTab];
  const hasShown = [false, false];
  try {
    await Promise.any(tabsOfOther.map((tab) => tab.waitForFunction(() => window.__shown.length > 0, { timeout: 8000, polling: 100 })));
  } catch {
    problems.push("browser notifications: no tab showed the notification");
  }
  await new Promise((resolve) => setTimeout(resolve, 1000));
  const counts = await Promise.all(tabsOfOther.map(shownCount));
  counts.forEach((count, i) => (hasShown[i] = count > 0));
  if (counts.join() !== "1,0" && counts.join() !== "0,1") problems.push(`browser notifications: the tabs showed ${counts.join(" and ")} notifications, not one in total`);
  const leader = tabsOfOther[hasShown[0] ? 0 : 1];
  const follower = tabsOfOther[hasShown[0] ? 1 : 0];
  const shown = await leader.evaluate(() => window.__shown.map((n) => `${n.title}: ${n.body}`));
  if (!shown[0]?.includes("Erin E2E: commented on SB-3 Ship it")) problems.push(`browser notifications: the leader showed ${JSON.stringify(shown)}`);

  // The leader closes; the other tab takes the lock over.
  await leader.close();
  await new Promise((resolve) => setTimeout(resolve, 1000));
  await commentOnWatched("Shown by the new leader");
  try {
    await follower.waitForFunction(() => window.__shown.length > 0, { timeout: 8000, polling: 100 });
    await follower.evaluate(() => window.__shown[0].onclick());
    await follower.waitForSelector(".card-dialog");
    await follower.waitForFunction((number) => location.pathname.endsWith(`/${number}`), { timeout: 5000 }, watchedCard.number).catch(() => {}); // the check below reports it
    if (!follower.url().endsWith(`/${watchedCard.number}`)) problems.push(`browser notifications: clicking one went to ${follower.url()}`);
  } catch {
    problems.push("browser notifications: no tab took over after the leader closed");
  }

  await other.close();
});

export const pushNotifications = defineStep("push-notifications", "push notifications and mail copies: no blocks while the server has them off, the worker shows a push for the user", ["browser-notifications"], async (ctx) => {
  const { browser, openSettingsPage, page, problems } = ctx;
  const startUrl = page.url();
  // The e2e server's public URL is plain http: push cannot be on, and nothing about it shows.
  await openSettingsPage("/settings/preferences");
  await page.waitForSelector("#notification-settings");
  const config = await page.evaluate(() => fetch("/api/me/push/config").then((response) => response.json()));
  if (config.enabled) problems.push(`push: the server has push on without an https public URL: ${JSON.stringify(config)}`);
  // Kept: the block loads the config after the page is up; this is the time a wrong block would take to show.
  await new Promise((resolve) => setTimeout(resolve, 1000));
  if (await page.$("#push-notification-settings")) problems.push("push: the settings show the push block while push is off");
  // The e2e server has no SMTP host either: mail copies are not available, and their block stays away.
  const mailSettings = await page.evaluate(() => fetch("/api/me/notification-settings").then((response) => response.json()));
  if (mailSettings.mail_available !== false || mailSettings.mail_notifications !== false || mailSettings.mail_confirmed !== false) problems.push(`mail copies: the settings say ${JSON.stringify(mailSettings)}`);
  if (await page.$("#mail-copies-settings")) problems.push("mail copies: the settings show the block while mail is off");
  if (mailSettings.daily_summary_available !== false || mailSettings.daily_summary !== false) problems.push(`summary email: the settings say ${JSON.stringify(mailSettings)}`);
  if (await page.$("#daily-summary-settings")) problems.push("summary email: the settings show the block while mail is off");
  const turnedOn = await page.evaluate(() =>
    fetch("/api/admin/settings", { method: "PATCH", headers: { "X-Requested-With": "lanes", "Content-Type": "application/json" }, body: JSON.stringify({ push_enabled: true }) }).then((response) => response.status),
  );
  if (turnedOn !== 400) problems.push(`push: turning push on without an https public URL answered ${turnedOn}, not 400`);

  // Headless Chrome cannot receive a push from a push service; the devtools protocol hands the worker one.
  const origin = new URL(page.url()).origin;
  await browser.defaultBrowserContext().overridePermissions(origin, ["notifications"]);
  const devtools = await page.createCDPSession();
  const registrations = [];
  devtools.on("ServiceWorker.workerRegistrationUpdated", (event) => registrations.push(...event.registrations));
  await devtools.send("ServiceWorker.enable");
  await page.waitForFunction(() => navigator.serviceWorker.controller);
  const registration = await (async () => {
    for (let waited = 0; waited < 5000; waited += 100) {
      const found = registrations.find((candidate) => candidate.scopeURL.startsWith(origin));
      if (found) return found;
      await new Promise((resolve) => setTimeout(resolve, 100));
    }
    return null;
  })();
  if (!registration) {
    problems.push("push: the devtools do not know the service worker");
    return;
  }
  const me = await page.evaluate(() => fetch("/api/me").then((response) => response.json()));
  const shownNotifications = () =>
    page.evaluate(async () => (await (await navigator.serviceWorker.ready).getNotifications()).map((notification) => `${notification.title}: ${notification.body} [${notification.tag}]`));
  const push = (payload) => devtools.send("ServiceWorker.deliverPushMessage", { origin, registrationId: registration.registrationId, data: JSON.stringify(payload) });
  const waitForShown = async (count) => {
    for (let waited = 0; waited < 5000; waited += 100) {
      const shown = await shownNotifications();
      if (shown.length >= count) return shown;
      await new Promise((resolve) => setTimeout(resolve, 100));
    }
    return shownNotifications();
  };

  await push({ v: 1, user_id: me.id, id: 1, reason: "mention", only_hidden: false, unread: 1, title: "Anna", body: "mentioned you in a comment on SB-3 Ship it (Sprint board)", url: "/", tag: "notification-1" });
  const shown = await waitForShown(1);
  if (shown.join() !== "Anna: mentioned you in a comment on SB-3 Ship it (Sprint board) [notification-1]") problems.push(`push: the worker showed ${JSON.stringify(shown)}`);

  // A push for somebody else never shows its text.
  await push({ v: 1, user_id: "00000000-0000-0000-0000-000000000000", id: 2, reason: "mention", only_hidden: false, unread: 1, title: "Secret", body: "private text", url: "/", tag: "notification-2" });
  const afterOther = await waitForShown(2);
  if (afterOther.some((text) => text.includes("private text") || text.includes("Secret"))) problems.push(`push: a push for another user showed its text: ${JSON.stringify(afterOther)}`);
  if (!afterOther.some((text) => text.startsWith("Lanes: You have a new notification"))) problems.push(`push: no generic notification for another user's push: ${JSON.stringify(afterOther)}`);
  await devtools.detach();
  await page.goto(startUrl);
}, { expects: [/400/] });
