// Takes the README screenshots (docs/assets/screenshots) from a seeded demo. Run it with
// `make readme-shots`: it needs the throwaway stack of run.sh (BASE_URL, PREVIEW_PORT) and Chrome.
// Everything is generated locally: avatars, board photo, covers and link preview pages are drawn
// on a canvas, nothing is fetched from the internet.
import { statSync } from "node:fs";
import { createServer } from "node:http";
import { fileURLToPath } from "node:url";
import puppeteer from "puppeteer-core";

const baseUrl = process.env.BASE_URL ?? "http://127.0.0.1:15173";
const chrome = process.env.CHROME ?? "/usr/bin/google-chrome-stable";
const shotsDir = fileURLToPath(new URL("../../docs/assets/screenshots", import.meta.url));
const maxShotBytes = 400 * 1024;
const password = "correct horse battery";

const browser = await puppeteer.launch({ executablePath: chrome, headless: true, args: ["--no-sandbox"] });
const page = await browser.newPage();
await page.goto(`${baseUrl}/login`);

/** Draws a picture on a canvas in the browser and returns its bytes. */
async function paint(kind, width, height, options = {}) {
  const base64 = await page.evaluate(
    (kind, width, height, options) => {
      const canvas = document.createElement("canvas");
      canvas.width = width;
      canvas.height = height;
      const context = canvas.getContext("2d");
      const blob = (x, y, radius, colour) => {
        const glow = context.createRadialGradient(x, y, 0, x, y, radius);
        glow.addColorStop(0, colour);
        glow.addColorStop(1, "rgba(255,255,255,0)");
        context.fillStyle = glow;
        context.fillRect(0, 0, width, height);
      };
      const sky = (from, to) => {
        const fill = context.createLinearGradient(0, 0, width, height);
        fill.addColorStop(0, from);
        fill.addColorStop(1, to);
        context.fillStyle = fill;
        context.fillRect(0, 0, width, height);
      };
      if (kind === "avatar") {
        context.fillStyle = options.colour;
        context.fillRect(0, 0, width, height);
        context.fillStyle = "#fff";
        context.font = `600 ${height * 0.42}px sans-serif`;
        context.textAlign = "center";
        context.textBaseline = "middle";
        context.fillText(options.initials, width / 2, height / 2 + height * 0.02);
      } else if (kind === "backdrop") {
        sky("#1b3b6f", "#1f8a8a");
        blob(width * 0.2, height * 0.15, height * 0.8, "rgba(120,170,255,0.45)");
        blob(width * 0.85, height * 0.9, height * 0.9, "rgba(120,230,200,0.40)");
        blob(width * 0.6, height * 0.2, height * 0.5, "rgba(255,255,255,0.12)");
      } else if (kind === "mockup") {
        // A pricing page wireframe: header, headline and three plans.
        sky("#eef3fb", "#dde8f7");
        context.fillStyle = "#fff";
        context.fillRect(0, 0, width, 46);
        context.fillStyle = "#3b6fd4";
        context.fillRect(24, 14, 70, 18);
        context.fillStyle = "#c7d3e6";
        for (let i = 0; i < 3; i++) context.fillRect(width - 270 + i * 90, 18, 64, 10);
        context.fillStyle = "#1c2b4a";
        context.fillRect(width / 2 - 140, 80, 280, 18);
        context.fillStyle = "#8a9bb8";
        context.fillRect(width / 2 - 200, 112, 400, 9);
        context.fillRect(width / 2 - 150, 130, 300, 9);
        const cardWidth = width * 0.26;
        for (let i = 0; i < 3; i++) {
          const x = width / 2 - cardWidth * 1.5 - 16 + i * (cardWidth + 16);
          context.fillStyle = i === 1 ? "#3b6fd4" : "#fff";
          context.fillRect(x, 170, cardWidth, height - 190);
          context.fillStyle = i === 1 ? "#fff" : "#1c2b4a";
          context.fillRect(x + 20, 192, 70, 12);
          context.fillRect(x + 20, 218, 110, 24);
          context.fillStyle = i === 1 ? "rgba(255,255,255,0.55)" : "#c7d3e6";
          for (let line = 0; line < 4; line++) context.fillRect(x + 20, 262 + line * 24, cardWidth - 60 - line * 10, 8);
        }
      } else if (kind === "teaser") {
        sky(options.from, options.to);
        blob(width * 0.8, height * 0.2, height * 0.8, "rgba(255,255,255,0.35)");
        blob(width * 0.1, height * 0.9, height * 0.7, "rgba(255,255,255,0.18)");
      }
      const type = kind === "backdrop" ? "image/jpeg" : "image/png";
      return canvas.toDataURL(type, 0.82).split(",")[1];
    },
    kind,
    width,
    height,
    options,
  );
  return Buffer.from(base64, "base64");
}

/** A client of the API with its own login, for seeding the demo through the real endpoints. */
class Client {
  cookie = "";

  async request(method, path, body) {
    const isForm = body instanceof FormData;
    const response = await fetch(`${baseUrl}/api${path}`, {
      method,
      headers: { "X-Requested-With": "lanes", ...(isForm ? {} : { "Content-Type": "application/json" }), Cookie: this.cookie },
      body: body === undefined ? undefined : isForm ? body : JSON.stringify(body),
    });
    const text = await response.text();
    if (!response.ok) throw new Error(`${method} ${path}: ${response.status} ${text}`);
    const sessionCookie = response.headers.getSetCookie().find((header) => header.startsWith("lanes_session="));
    if (sessionCookie) this.cookie = sessionCookie.split(";")[0];
    return text ? JSON.parse(text) : null;
  }

  upload(method, path, bytes, filename, type) {
    const form = new FormData();
    form.set("file", new Blob([bytes], { type }), filename);
    return this.request(method, path, form);
  }
}

const people = [
  { name: "Mara Lindqvist", email: "mara@example.com", colour: "#3b6fd4" },
  { name: "Jonas Weber", email: "jonas@example.com", colour: "#2f9e8f" },
  { name: "Priya Nair", email: "priya@example.com", colour: "#c2467a" },
  { name: "Tomás Ibarra", email: "tomas@example.com", colour: "#d9822b" },
];
const clients = {};
for (const person of people) {
  const client = new Client();
  const initials = person.name.split(" ").map((part) => part[0]).join("");
  await client.request("POST", "/auth/register", { email: person.email, name: person.name, password });
  // The first account is the admin, who opens registration for the others.
  if (person === people[0]) {
    await client.request("POST", "/me/sudo", { password }); // changing server settings needs the password again
    await client.request("PATCH", "/admin/settings", { registration_mode: "open" });
  }
  await client.upload("PUT", "/me/avatar", await paint("avatar", 256, 256, { initials, colour: person.colour }), "avatar.png", "image/png");
  client.id = (await client.request("GET", "/me")).id;
  clients[person.name.split(" ")[0]] = client;
}
const { Mara, Jonas, Priya, Tomás } = clients;

/** The end of the working day, the given number of days from now. */
const day = (offset) => {
  const date = new Date(Date.now() + offset * 86_400_000);
  date.setHours(17, 0, 0, 0);
  return date.toISOString();
};

// Link previews are fetched by the e2e build of the server from this page (run.sh gives the port).
const previewPages = {
  "/changelog": { title: "Writing a changelog people read", description: "Patterns for release notes that customers open.", site: "Interface Review", from: "#7b5fd0", to: "#d65f9b" },
};
const previewServer = createServer(async (request, response) => {
  const found = previewPages[request.url.replace("/teaser.png", "")];
  if (request.url.endsWith("/teaser.png")) {
    response.writeHead(200, { "Content-Type": "image/png" }).end(await paint("teaser", 640, 360, found));
  } else if (found) {
    response.writeHead(200, { "Content-Type": "text/html" });
    response.end(`<!doctype html><html><head><title>${found.title}</title>
      <meta property="og:title" content="${found.title}"><meta property="og:description" content="${found.description}">
      <meta property="og:site_name" content="${found.site}"><meta property="og:image" content="${request.url}/teaser.png"></head><body></body></html>`);
  } else {
    response.writeHead(404).end();
  }
});
await new Promise((resolve) => previewServer.listen(Number(process.env.PREVIEW_PORT), "127.0.0.1", resolve));
const previewUrl = `http://127.0.0.1:${previewServer.address().port}`;

const team = await Mara.request("POST", "/teams", { name: "Platform", description: "Web, infrastructure and design" });
for (const colleague of [Jonas, Priya, Tomás]) {
  await Mara.request("POST", `/teams/${team.id}/members`, { user_id: colleague.id, role: "member" });
}

/** Creates a board with empty lists of the given titles. */
async function makeBoard(client, title, background, listTitles, owner = {}) {
  const created = await client.request("POST", "/boards", { title, background, ...owner });
  const lists = [];
  for (const listTitle of listTitles) lists.push(await client.request("POST", `/boards/${created.id}/lists`, { title: listTitle }));
  return { board: created, lists };
}

// The hero board: a team board with a generated photo as background.
const { board: relaunch, lists: [backlog, progress, review, done] } = await makeBoard(Mara, "Website relaunch", "gradient:ocean", ["Backlog", "In progress", "Review", "Done"], { owner_team_id: team.id });
await Mara.upload("POST", `/boards/${relaunch.id}/background-image`, await paint("backdrop", 1920, 1080), "backdrop.jpg", "image/jpeg");
await Mara.request("PUT", `/boards/${relaunch.id}/star`);

const labelColours = { Content: "green", Research: "yellow", SEO: "orange", Legal: "red", Design: "purple", Frontend: "blue" };
const labels = {};
const defaultLabels = (await Mara.request("GET", `/boards/${relaunch.id}`)).labels;
for (const [index, [name, color]] of Object.entries(labelColours).entries()) {
  labels[name] = (await Mara.request("PATCH", `/labels/${defaultLabels[index].id}`, { name, color })).id;
}
labels.Infrastructure = (await Mara.request("POST", `/boards/${relaunch.id}/labels`, { name: "Infrastructure", color: "sky" })).id;

/** Creates a card with everything the demo wants on it. */
async function seedCard(list, spec) {
  const card = await Mara.request("POST", `/lists/${list.id}/cards`, { title: spec.title });
  const patch = {};
  if (spec.description) patch.description = spec.description;
  if (spec.due !== undefined) patch.due_at = day(spec.due);
  if (spec.dueComplete) patch.due_complete = true;
  if (spec.cover) patch.cover_color = spec.cover;
  if (Object.keys(patch).length) await Mara.request("PATCH", `/cards/${card.id}`, patch);
  for (const name of spec.labels ?? []) await Mara.request("PUT", `/cards/${card.id}/labels/${labels[name]}`);
  for (const member of spec.members ?? []) await Mara.request("PUT", `/cards/${card.id}/members/${clients[member].id}`);
  if (spec.checklist) {
    const checklist = await Mara.request("POST", `/cards/${card.id}/checklists`, { title: spec.checklist.title ?? "Checklist" });
    for (const [text, isDone] of spec.checklist.items) {
      const item = await Mara.request("POST", `/checklists/${checklist.id}/items`, { text });
      if (isDone) await Mara.request("PATCH", `/checklist-items/${item.id}`, { done: true });
    }
  }
  for (const [author, text] of spec.comments ?? []) await clients[author].request("POST", `/cards/${card.id}/comments`, { body: text });
  return card;
}

const checks = (...items) => ({ items: items.map(([text, isDone]) => [text, isDone === true]) });
await seedCard(backlog, {
  title: "Audit landing page copy",
  labels: ["Content"],
  members: ["Priya"],
  due: 9,
  checklist: checks(["Homepage", false], ["Pricing", false], ["Product pages", false], ["Footer and legal", false]),
});
await seedCard(backlog, {
  title: "Plan the redirect map for legacy URLs",
  labels: ["SEO", "Infrastructure"],
  members: ["Tomás"],
  checklist: checks(["Export old sitemap", true], ["Map top 200 pages", true], ["Map the blog", false], ["Test with a crawler", false], ["Review with SEO", false], ["Ship to staging", false]),
});
await seedCard(backlog, {
  title: "Compare headless CMS options",
  description: "Shortlist three options and score them on editor experience, hosting and price.",
  labels: ["Research"],
  members: ["Jonas"],
  comments: [["Jonas", "Two of the three have a self-hosted edition."], ["Priya", "Editors liked the second demo best."]],
});
await seedCard(backlog, { title: "Write a friendlier 404 page", labels: ["Content", "Frontend"], members: ["Jonas"] });
await seedCard(backlog, { title: "Refresh the team page photos", labels: ["Design"], members: ["Priya"], due: 21 });
await seedCard(backlog, { title: "Accessibility review of the main navigation", labels: ["Design", "Frontend"], members: ["Priya", "Mara"], due: 14 });

const pricing = await seedCard(progress, {
  title: "Build the new pricing page",
  description:
    "Rebuild the pricing page on the new design system.\n\n- Three plans with a monthly and yearly toggle\n- Comparison table that collapses on phones",
  labels: ["Frontend", "Design"],
  members: ["Mara", "Jonas"],
  due: 3,
  checklist: { title: "Launch tasks", ...checks(["Plan cards and toggle", true], ["Comparison table", true], ["FAQ section", false], ["Phone layout", false]) },
  comments: [
    ["Priya", 'Final copy for the plan names is in the doc. The yearly badge reads "2 months free".'],
    ["Jonas", "Toggle is done; the table needs the new icon set."],
    ["Mara", "Thanks both. I will review the phone layout on Thursday."],
  ],
});
await Mara.upload("POST", `/cards/${pricing.id}/attachments`, await paint("mockup", 800, 420), "pricing-page-mockup.png", "image/png");

await seedCard(progress, {
  title: "Migrate blog posts to Markdown",
  labels: ["Content"],
  members: ["Priya"],
  checklist: checks(["Export posts", true], ["Convert images", true], ["Fix broken embeds", true], ["Front matter", true], ["Redirects", true], ["Authors", true], ["Tags", true], ["Review 40 oldest posts", false], ["Review 40 newest posts", false], ["Archive the old CMS", false], ["Announce the freeze", false], ["Switch the feed", false]),
  comments: [["Priya", "Embeds are the slow part."]],
});
await seedCard(progress, {
  title: "Set up preview deployments",
  description: `Every pull request gets its own URL. Release notes should read like this: ${previewUrl}/changelog`,
  labels: ["Infrastructure"],
  members: ["Tomás"],
  due: 5,
});

const hero = await seedCard(review, { title: "Homepage hero illustration", labels: ["Design"], members: ["Priya"], comments: [["Priya", "Two variants attached."]] });
const heroPicture = await Mara.upload("POST", `/cards/${hero.id}/attachments`, await paint("teaser", 800, 420, { from: "#1f8a8a", to: "#3b6fd4" }), "hero-illustration.png", "image/png");
await Mara.request("PATCH", `/cards/${hero.id}`, { cover_attachment_id: heroPicture.id });
await seedCard(review, {
  title: "Image optimisation pipeline",
  labels: ["Frontend", "Infrastructure"],
  members: ["Tomás", "Mara"],
  due: 1,
  checklist: checks(["Resize on upload", true], ["WebP output", true], ["Lazy loading", true], ["Cache headers", true]),
});
await seedCard(review, { title: "Cookie banner wording", labels: ["Legal", "Content"], members: ["Jonas"], due: -2 });

await seedCard(done, { title: "Choose the new colour palette", cover: "green", labels: ["Design"], members: ["Priya"], due: -6, dueComplete: true });
await seedCard(done, { title: "Switch analytics to a cookieless setup", labels: ["Infrastructure"], members: ["Tomás"], due: -4, dueComplete: true, comments: [["Tomás", "Data is flowing, no banner needed for it."]] });
await seedCard(done, { title: "Kick-off with stakeholders", labels: ["Research"], members: ["Mara"], due: -20, dueComplete: true });
await seedCard(done, {
  title: "Inventory of current pages",
  labels: ["SEO"],
  members: ["Mara", "Priya"],
  checklist: checks(["Crawl the site", true], ["Tag owners", true], ["Mark pages to drop", true]),
});

// The other boards, so that the home page is populated.
const { board: infrastructure } = await makeBoard(Mara, "Infrastructure roadmap", "gradient:night", ["Now", "Next", "Later"], { owner_team_id: team.id });
await makeBoard(Priya, "Design system", "gradient:berry", ["Ideas", "Building", "Shipped"], { owner_team_id: team.id });
await makeBoard(Mara, "Reading list", "gradient:forest", ["To read", "Reading", "Finished"]);
await makeBoard(Mara, "Weekend projects", "gradient:sunset", ["Ideas", "In the workshop"]);
const { board: talk } = await makeBoard(Jonas, "Conference talk", "color:#486581", ["Outline", "Slides"]);
await Jonas.request("POST", `/boards/${talk.id}/members`, { user_id: Mara.id, role: "editor" });
await Mara.request("PUT", `/boards/${infrastructure.id}/star`);

// Creating a card watches it; keep the eye on two cards so the badges look like real use.
const watched = new Set([pricing.id, hero.id]);
for (const card of (await Mara.request("GET", `/boards/${relaunch.id}`)).cards) {
  if (!watched.has(card.id)) await Mara.request("DELETE", `/cards/${card.id}/watch`);
}
await Mara.request("POST", "/notifications/read-all");

/** Opens a path as Mara in the given theme and size, waits for the pictures and takes the shot. */
async function shoot(name, theme, path, viewport) {
  await Mara.request("PATCH", "/me", { theme });
  await page.setCookie({ name: "lanes_session", value: Mara.cookie.split("=")[1], url: baseUrl });
  await page.setViewport(viewport);
  await page.goto(`${baseUrl}${path}`);
  await page.waitForSelector(path.includes("/c/") ? ".card-dialog" : ".topbar");
  if (path === `/b/${relaunch.id}`) await page.waitForSelector(".card-front .link-preview.compact img");
  // Lazy images off screen would never load; make them load now.
  await page.evaluate(() => [...document.images].forEach((image) => (image.loading = "eager")));
  await page.waitForFunction(() => [...document.images].every((image) => image.complete));
  await page.evaluate(() => document.activeElement?.blur());
  const file = `${shotsDir}/${name}-${theme}.png`;
  await page.screenshot({ path: file });
  const bytes = statSync(file).size;
  console.log(`${name}-${theme}.png ${Math.round(bytes / 1024)} KB`);
  if (bytes > maxShotBytes) throw new Error(`${file} is over ${maxShotBytes / 1024} KB`);
}

const desktop = { width: 1440, height: 900 };
const tallDesktop = { width: 1440, height: 1260 };
const phone = { width: 390, height: 844, deviceScaleFactor: 2, isMobile: true, hasTouch: true };
for (const theme of ["light", "dark"]) {
  await shoot("board", theme, `/b/${relaunch.id}`, desktop);
  await shoot("card", theme, `/b/${relaunch.id}/c/${pricing.id}`, tallDesktop);
  await shoot("home", theme, "/", desktop);
  await shoot("phone", theme, `/b/${relaunch.id}`, phone);
  await shoot("phone-card", theme, `/b/${relaunch.id}/c/${pricing.id}`, phone);
}

previewServer.close();
await browser.close();
