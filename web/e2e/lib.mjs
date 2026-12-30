// What the browser scripts of this folder share (smoke.mjs, ci-smoke.mjs, readme-shots.mjs): the
// browser, the page helpers, the API clients and the problem report.
import { mkdirSync } from "node:fs";
import puppeteer, { TimeoutError } from "puppeteer-core";
import { totpCode } from "./totp.mjs";

export const baseUrl = process.env.BASE_URL ?? "http://127.0.0.1:15173";
const chromePath = process.env.CHROME ?? "/usr/bin/google-chrome-stable";
const waitMs = 10000;

/** The id of the board the page shows; its address has the board's slug (or the id, for readers). */
export async function boardIdOfPage(page, api) {
  const segment = new URL(page.url()).pathname.split("/")[2];
  return /^[0-9a-f]{8}-[0-9a-f-]{27}$/.test(segment) ? segment : (await api(`/refs/${segment}`)).board_id;
}

/** Whether the address is that of a card: /b/LT/42 for members, /b/<id>/c/<id> for everybody else. */
export const isCardAddress = (url) => /^\/b\/[^/]+\/(\d+|c\/[^/]+)$/.test(new URL(url).pathname);

export const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));

/**
 * Polls until `check` is true, and says whether it was within `timeoutMs`. For what only shows
 * on the server, as the page has nothing to wait for.
 */
export async function waitUntil(check, { timeoutMs = 5000, pollMs = 100 } = {}) {
  const deadline = Date.now() + timeoutMs;
  while (!(await check())) {
    if (Date.now() >= deadline) return false;
    await sleep(pollMs);
  }
  return true;
}

export const logStep = (name) => console.log(`- ${name}`);

export function launchBrowser() {
  return puppeteer.launch({ executablePath: chromePath, headless: true, args: ["--no-sandbox"] });
}

/**
 * Collects what the page does wrong into `problems`: uncaught errors and console errors, except
 * the ones `isExpected(text)` accepts. `label` names the page in the messages when a script has
 * several.
 */
export function watchPage(page, problems, { label = "", isExpected = () => false } = {}) {
  const where = label ? ` (${label})` : "";
  page.on("console", (message) => {
    if (message.type() === "error" && !isExpected(message.text())) problems.push(`console${where}: ${message.text()}`);
  });
  page.on("pageerror", (error) => problems.push(`pageerror${where}: ${error.message}`));
}

/**
 * Console errors that a test provokes on purpose (a revoked board answers 404, a wrong password 403,
 * a cut connection fails every request) are no problem while the test that provokes them runs.
 * `expect` opens such a window and returns the function that closes it; `expectDuring` is the
 * window around one block. A window closes a little late, as the browser can report a failed
 * request after the one that caused it (more often on a busy machine).
 */
export function createErrorExpectations() {
  const lateReportMs = 2000;
  const patterns = new Set();

  function expect(pattern) {
    patterns.add(pattern);
    return () => setTimeout(() => patterns.delete(pattern), lateReportMs).unref();
  }

  async function expectDuring(pattern, run) {
    const close = expect(pattern);
    try {
      return await run();
    } finally {
      close();
    }
  }

  return { isExpected: (text) => [...patterns].some((pattern) => pattern.test(text)), expect, expectDuring };
}

/**
 * Helpers that work on `page` by default; most take `target` (another page or a frame) as the last
 * argument. Screenshots go to `shotsDir`.
 */
export function createHelpers(page, { shotsDir } = {}) {
  if (shotsDir) mkdirSync(shotsDir, { recursive: true });

  /**
   * Waits for the first element of the selector whose text contains the given text to render (the
   * UI often updates right after an API call) and returns it.
   */
  async function waitForText(selector, text, target = page) {
    const handle = await target
      .waitForFunction(
        (selector, text) => [...document.querySelectorAll(selector)].find((el) => el.textContent.includes(text)),
        { timeout: waitMs },
        selector,
        text,
      )
      .catch((error) => error);
    const element = handle instanceof Error ? null : handle.asElement();
    if (!element) throw new Error(`no ${selector} with text "${text}"${handle instanceof Error ? ` (${handle.message})` : ""}`);
    return element;
  }

  async function clickText(selector, text, target = page) {
    await (await waitForText(selector, text, target)).click();
  }

  /**
   * Waits until no CSS transition or animation is running (a theme or size change fades, a panel
   * slides in), so that a screenshot shows the end state. Animations that never end are left out.
   */
  const settle = (target = page) =>
    target.waitForFunction(
      () => document.getAnimations().every((animation) => animation.playState !== "running" || animation.effect.getComputedTiming().iterations === Infinity),
      { polling: 50, timeout: 5000 },
    );

  /**
   * Resolves when the API has answered a request with this method to this path. Start it before
   * the action that sends the request, and await it after.
   */
  const waitForApi = (method, path, target = page) => {
    const answer = target.waitForResponse((response) => response.request().method() === method && response.url().includes(`/api${path}`), { timeout: waitMs });
    // When the action in between fails, nobody awaits this any more; it must not take the process down when the browser closes.
    answer.catch(() => {});
    return answer;
  };

  /**
   * Clicks the element the selector finds when the click happens: it waits (up to `timeout`) until
   * the element is attached, visible, enabled and has stopped moving, and looks the element up
   * again when a render replaced it. Use it for what the page renders again right before (a save,
   * a viewport switch); a handle from `page.$` would be the detached node of the old render. A
   * timeout names the selector (it is still a TimeoutError, for loops that click again), and the
   * stack names the step; a bare locator timeout says only "Timed out after waiting 30000ms".
   */
  async function clickWhenStable(selector, { timeout = waitMs, target = page } = {}) {
    try {
      await target.locator(selector).setTimeout(timeout).click();
    } catch (cause) {
      const ErrorType = cause instanceof TimeoutError ? TimeoutError : Error;
      throw new ErrorType(`clicking ${selector} failed: ${cause.message}`, { cause });
    }
  }

  async function typeInto(selector, text) {
    await page.waitForSelector(selector);
    await page.type(selector, text);
  }

  const shot = (name) => page.screenshot({ path: `${shotsDir}/${name}.png` });

  /** Reads from the API with the session of the page. */
  const api = (path) => page.evaluate(async (path) => (await fetch(`/api${path}`)).json(), path);

  /** Sends a JSON request to the API with the session of `target`. */
  const apiSend = (method, path, body, target = page) =>
    target.evaluate(
      async (method, path, body) => {
        const response = await fetch(`/api${path}`, {
          method,
          headers: { "X-Requested-With": "lanes", "Content-Type": "application/json" },
          body: JSON.stringify(body),
        });
        return response.status === 204 ? null : response.json();
      },
      method,
      path,
      body,
    );

  return { clickText, clickWhenStable, waitForText, typeInto, shot, settle, api, apiSend, waitForApi };
}

/** The registration form: the user is logged in once the top bar shows their avatar. */
export async function registerThroughForm(page, { name, email, password }) {
  await page.goto(`${baseUrl}/register`);
  await page.waitForSelector('input[autocomplete="name"]');
  await page.type('input[autocomplete="name"]', name);
  await page.type('input[type="email"]', email);
  await page.type('input[type="password"]', password);
  await page.click("button.primary");
  await page.waitForSelector(".topbar .avatar");
}

/**
 * Fills in and sends the login form; what follows depends on where the login leads. For an account
 * with two-step verification pass its `secret` (bytes): the page that asks for the code is filled in
 * too.
 */
export async function submitLoginForm(page, { email, password, secret }) {
  await page.waitForSelector('input[type="email"]');
  await page.type('input[type="email"]', email);
  await page.type('input[type="password"]', password);
  await page.click("button.primary");
  if (!secret) return;
  await page.waitForSelector('input[autocomplete="one-time-code"]');
  await page.type('input[autocomplete="one-time-code"]', totpCode(secret));
  await page.click("button.primary");
}

/** A client of the API with its own login, for seeding through the real endpoints (no browser). */
export class Client {
  cookie = "";
  // The cookie of a second login step that is pending (see login).
  challengeCookie = "";

  async request(method, path, body) {
    const isForm = body instanceof FormData;
    const cookies = [this.cookie, this.challengeCookie].filter(Boolean).join("; ");
    const response = await fetch(`${baseUrl}/api${path}`, {
      method,
      headers: { "X-Requested-With": "lanes", ...(isForm ? {} : { "Content-Type": "application/json" }), Cookie: cookies },
      body: body === undefined ? undefined : isForm ? body : JSON.stringify(body),
    });
    const text = await response.text();
    if (!response.ok) throw new Error(`${method} ${path}: ${response.status} ${text}`);
    const setCookies = response.headers.getSetCookie();
    const sessionCookie = setCookies.find((header) => header.startsWith("lanes_session="));
    if (sessionCookie) this.cookie = sessionCookie.split(";")[0];
    const challengeCookie = setCookies.find((header) => header.startsWith("lanes_2fa="));
    if (challengeCookie) {
      // The server ends the challenge by sending the cookie again with no value.
      const pair = challengeCookie.split(";")[0];
      this.challengeCookie = pair === "lanes_2fa=" ? "" : pair;
    }
    return text ? JSON.parse(text) : null;
  }

  /**
   * Logs in with the password. An account with two-step verification answers 202; with its `secret`
   * (bytes) the code is computed and sent, which makes the session.
   */
  async login(email, password, { secret } = {}) {
    const answer = await this.request("POST", "/auth/login", { email, password });
    if (!answer?.two_factor_required) return answer;
    if (!secret) throw new Error(`login of ${email}: the account asks for a second step and no secret was given`);
    return this.request("POST", "/auth/two-factor", { code: totpCode(secret) });
  }

  upload(method, path, bytes, filename, type) {
    const form = new FormData();
    form.set("file", new Blob([bytes], { type }), filename);
    return this.request(method, path, form);
  }
}

/** Closes the browser and ends the process with the list of problems, if there are any. */
export async function finish(browser, problems) {
  await browser.close();
  if (problems.length) console.log(`\n${problems.length} problem(s):\n${problems.join("\n")}`);
  else console.log("\nno problems");
  // Exits even when a step that did not run to its end left a server open (the link preview site).
  process.exit(problems.length ? 1 : 0);
}
