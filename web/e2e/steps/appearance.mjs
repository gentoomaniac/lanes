// Steps that look at screens in light, dark and phone layouts.
import { baseUrl } from "../lib.mjs";
import { defineStep } from "../runner.mjs";

export const homePage = defineStep("home-page", "home page", ["register"], async (ctx) => {
  const { page, shot } = ctx;
  await page.goto(`${baseUrl}/`);
  await page.waitForSelector(".tile");
  await shot("05f-home-light");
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
