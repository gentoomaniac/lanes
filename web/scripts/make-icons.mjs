// Renders the app icons in web/public from the logo with headless Chrome: `make icons`.
// The PNGs are committed; run this only when the mark changes.
import { readFileSync } from "node:fs";
import puppeteer from "puppeteer-core";

const BRAND_COLOR = "#5c5878";
const chrome = process.env.CHROME ?? "/usr/bin/google-chrome-stable";
const logo = readFileSync(new URL("../../docs/assets/logo.svg", import.meta.url), "utf8");
const outDir = new URL("../public/", import.meta.url);

// markShare is how much of the icon the mark covers. The maskable icon keeps the mark inside
// the central circle that Android may crop to; the others show the mark's own rounded square
// (the apple icon is filled to the corners because iOS rounds them itself).
const icons = [
  { file: "icon-192.png", size: 192, markShare: 1, isTransparent: true },
  { file: "icon-512.png", size: 512, markShare: 1, isTransparent: true },
  { file: "icon-maskable-512.png", size: 512, markShare: 0.66, isTransparent: false },
  { file: "apple-touch-icon.png", size: 180, markShare: 1, isTransparent: false },
];

const browser = await puppeteer.launch({ executablePath: chrome, headless: true, args: ["--no-sandbox"] });
const page = await browser.newPage();
for (const { file, size, markShare, isTransparent } of icons) {
  await page.setViewport({ width: size, height: size });
  const markSize = Math.round(size * markShare);
  await page.setContent(`<style>
      html, body { margin: 0; width: ${size}px; height: ${size}px; background: ${isTransparent ? "transparent" : BRAND_COLOR}; }
      body { display: grid; place-items: center; }
      svg { width: ${markSize}px; height: ${markSize}px; }
    </style>${logo}`);
  await page.screenshot({ path: new URL(file, outDir).pathname, omitBackground: isTransparent });
}
await browser.close();
