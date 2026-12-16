// Steps that look at screens in light, dark and phone layouts.
import { baseUrl } from "../lib.mjs";
import { defineStep } from "../runner.mjs";

export const homePage = defineStep("home-page", "home page", ["register"], async (ctx) => {
  const { page, shot } = ctx;
  await page.goto(`${baseUrl}/`);
  await page.waitForSelector(".tile");
  await shot("05f-home-light");
});

export const recentBoards = defineStep("recent-boards", "home page: recently viewed boards under the starred ones, newest first", ["home-page"], async (ctx) => {
  const { apiSend, page, problems, shot } = ctx;
  const [firstSeen, lastSeen] = [await apiSend("POST", "/boards", { title: "Seen first" }), await apiSend("POST", "/boards", { title: "Seen last" })];
  for (const board of [firstSeen, lastSeen]) {
    await page.goto(`${baseUrl}/b/${board.id}`);
    await page.waitForSelector(".board-page");
  }
  await page.goto(`${baseUrl}/`);
  await page.waitForSelector(".home-section .tile");
  const sections = await page.$$eval(".home-section", (all) =>
    all.map((section) => ({ heading: section.querySelector("h2").textContent.trim(), titles: [...section.querySelectorAll(".tile-title")].map((tile) => tile.textContent) })),
  );
  const recentIndex = sections.findIndex((section) => section.heading === "Recently viewed");
  const starredIndex = sections.findIndex((section) => section.heading.includes("Starred boards"));
  if (recentIndex < 0 || recentIndex !== starredIndex + 1 || sections[recentIndex].titles.slice(0, 2).join() !== "Seen last,Seen first") {
    problems.push(`recently viewed: ${JSON.stringify(sections.map((section) => [section.heading, section.titles.slice(0, 3)]))}`);
  }
  await shot("05f-home-recent-light");
});

export const settingsShell = defineStep("settings-shell", "settings shell: personal, server and board settings look alike, light and dark, desktop and phone", ["admin-overview", "card-links"], async (ctx) => {
  const { boardId, page, shot, switchViewport } = ctx;
  const shellPages = [
    ["personal", "/settings/preferences"],
    ["server", "/admin/general"],
    ["board", `/b/${boardId}/settings/people`],
  ];
  const shootShellPages = async (size) => {
    for (const [name, path] of shellPages) {
      await page.goto(`${baseUrl}${path}`);
      await page.waitForSelector(".settings-page h1");
      for (const theme of ["light", "dark"]) {
        await page.evaluate((theme) => (document.documentElement.dataset.theme = theme), theme);
        await shot(`17-settings-shell-${name}-${theme}-${size}`);
      }
      await page.evaluate(() => (document.documentElement.dataset.theme = "light"));
    }
  };
  await shootShellPages("desktop");
  await switchViewport({ width: 390, height: 780, isMobile: true, hasTouch: true });
  await shootShellPages("phone");
  await switchViewport({ width: 1280, height: 800 });
});

export const phoneWidthLight = defineStep("phone-width-light", "phone width, light", ["chat"], async (ctx) => {
  const { boardId, closeChat, page, shot } = ctx;
  await page.setViewport({ width: 390, height: 780, isMobile: true, hasTouch: true });
  await page.goto(`${baseUrl}/b/${boardId}`);
  await page.waitForSelector(".card-front");
  await shot("08z-board-phone-light");
  if (await page.$(".chat-panel:not([hidden])")) await closeChat(page); // on phones it covers the board
  await page.click(".card-front");
  await page.waitForSelector(".card-dialog");
  await shot("08z2-card-phone-light");
  await page.keyboard.press("Escape");
  await page.setViewport({ width: 1280, height: 800 });
});

export const darkTheme = defineStep("dark-theme", "dark theme", ["register"], async (ctx) => {
  const { clickText, openSettingsPage, page, settle, shot } = ctx;
  await page.waitForSelector(".topbar .avatar-button");
  await openSettingsPage("/settings/preferences");
  await clickText(".settings-page .segmented button", "Dark");
  await settle();
  await shot("06-profile-dark");
  await page.goBack();
  await shot("06b-home-dark");
});

export const phoneWidth = defineStep("phone-width", "phone width", ["chat"], async (ctx) => {
  const { closeChat, page, shot } = ctx;
  await page.setViewport({ width: 390, height: 780, isMobile: true, hasTouch: true });
  await shot("09-chat-phone");
  await closeChat(page);
  await shot("09-board-phone");
  await page.click(".card-front");
  await page.waitForSelector(".card-dialog");
  await shot("10-card-phone");
  await page.keyboard.press("Escape");
});
