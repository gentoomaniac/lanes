// Steps of the service worker's saved data, the cut connection and the logout that cannot be sent.
import { baseUrl, boardIdOfPage, sleep } from "../lib.mjs";
import { defineStep } from "../runner.mjs";

export const offlineReading = defineStep("offline-reading", "offline: the saved board and card can be read, nothing can be changed, nothing is sent", ["card-front"], async (ctx) => {
  const { api, apiSend, page, problems, setOffline, settle, shot, switchViewport, waitForSavedData } = ctx;
  const savedBoardId = await boardIdOfPage(page, api);
  // Opened by its id, the address becomes the slug one with the id in the history state, which a reload without a connection keeps.
  const savedBoardUrl = `${baseUrl}/b/${savedBoardId}${new URL(page.url()).search}`;
  const savedBoardPath = `/api/boards/${savedBoardId}`;
  // In a browser tab nothing is saved unless the user chooses so.
  await page.goto(savedBoardUrl);
  await page.waitForSelector(".card-front");
  // Kept: that nothing is saved has no moment to wait for; this is the time a wrong save would take.
  await sleep(1000);
  await waitForSavedData(false, null);
  await page.evaluate(() => localStorage.setItem("lanes-offline-saving", "on"));
  // The first load tells the worker to save, the second one is saved.
  await page.reload();
  await page.waitForSelector(".card-front");
  // Kept: the worker takes the switch from the first load's message, and nothing in the page shows that it did.
  await sleep(500);
  await page.reload();
  await page.waitForSelector(".card-front");
  await page.click(".card-front");
  await page.waitForSelector(".card-dialog .inline-edit.editable");
  const savedTitle = await page.$eval(".card-dialog .inline-edit", (el) => el.textContent);
  await page.keyboard.press("Escape");
  await waitForSavedData(true, savedBoardPath);
  const inboxTitle = `Saved inbox card ${Date.now()}`;
  const inboxCard = await apiSend("POST", "/inbox/cards", { title: inboxTitle });
  await page.goto(`${baseUrl}/inbox`);
  await page.waitForSelector(".inbox-card-title");
  await waitForSavedData(true, "/api/inbox");
  await page.goto(savedBoardUrl);
  await page.waitForSelector(".card-front");
  const writesWhileOffline = [];
  page.on("request", (request) => request.method() !== "GET" && request.url().includes("/api/") && writesWhileOffline.push(request.url()));
  await setOffline(true);
  await page.reload();
  await page.waitForSelector(".card-front");
  await page.waitForSelector(".connection-pill", { timeout: 10000 });
  if (await page.$(".composer-open")) problems.push("offline: the board still offers to add lists or cards");
  await shot("05h-offline-board-light");
  await page.evaluate(() => (document.documentElement.dataset.theme = "dark"));
  await shot("05h-offline-board-dark");
  await switchViewport({ width: 390, height: 780, isMobile: true, hasTouch: true });
  await page.waitForSelector(".card-front");
  await settle();
  await shot("05h-offline-board-phone");
  // On a phone the archive button sits above the chat launcher, so both stay clickable.
  const coveredOnPhone = await page.evaluate(() =>
    [".chat-rail-button", ".archive-button"].filter((selector) => {
      const element = document.querySelector(selector);
      if (!element) return false;
      const box = element.getBoundingClientRect();
      return !element.contains(document.elementFromPoint(box.x + box.width / 2, box.y + box.height / 2));
    }),
  );
  if (coveredOnPhone.length) problems.push(`phone board: covered buttons ${coveredOnPhone.join(", ")}`);
  await switchViewport({ width: 1280, height: 800 });
  await page.waitForSelector(".card-front");
  await page.click(".card-front");
  await page.waitForSelector(".card-dialog");
  if ((await page.$eval(".card-dialog .inline-edit", (el) => el.textContent)) !== savedTitle) problems.push("offline: the card does not show its saved title");
  if (await page.$(".card-dialog .inline-edit.editable, .card-dialog textarea")) problems.push("offline: the card dialog still offers editing");
  await shot("05h-offline-card");
  await page.keyboard.press("Escape");
  await page.goto(`${baseUrl}/inbox`);
  await page.waitForSelector(".inbox-card-title");
  const savedInboxTitles = await page.$$eval(".inbox-card-title", (els) => els.map((el) => el.textContent));
  if (!savedInboxTitles.includes(inboxTitle)) problems.push("offline: the inbox does not show its saved card");
  if (!(await page.$eval('input[aria-label="Add to the inbox"]', (el) => el.disabled))) problems.push("offline: the inbox still offers to add a card");
  await page.goto(savedBoardUrl);
  await page.waitForSelector(".card-front");
  await setOffline(false);
  await page.waitForFunction(() => !document.querySelector(".connection-pill"), { timeout: 20000 });
  await page.waitForSelector(".card-front");
  await page.waitForFunction(() => !document.querySelector(".live-status"), { timeout: 10000 });
  if (writesWhileOffline.length) problems.push(`offline: writes were sent: ${writesWhileOffline.join(", ")}`);
  // The inbox step expects an empty inbox.
  await apiSend("PATCH", `/cards/${inboxCard.id}`, { archived: true });
  await apiSend("DELETE", `/cards/${inboxCard.id}`);
  Object.assign(ctx, { savedBoardPath, savedBoardUrl });
});

export const savedDataCleared = defineStep("saved-data-cleared", "saved data is cleared by a revoked board, a 401, another user and the switch", ["offline-reading"], async (ctx) => {
  const { apiSend, clickText, expectErrorsDuring, openSettingsPage, page, problems, savedBoardPath, savedBoardUrl, unique, waitForSavedData } = ctx;
  const fetchApiStatus = (path) => page.evaluate((path) => fetch(path).then((response) => response.status), path);
  // A first load may be met by the worker still holding another user, which it then drops: what a later load reads is saved.
  const openAndSave = async (url, path) => {
    await page.goto(url);
    await page.waitForSelector('[aria-label="Board menu"]');
    // Kept: the worker finishes dropping the other user's data without showing it in the page.
    await sleep(800);
    await page.reload();
    await page.waitForSelector('[aria-label="Board menu"]');
    await waitForSavedData(true, path);
  };
  const doomed = await apiSend("POST", "/boards", { title: "Doomed", visibility: "members" });
  await openAndSave(`${baseUrl}/b/${doomed.id}`, `/api/boards/${doomed.id}`);
  await apiSend("DELETE", `/boards/${doomed.id}`);
  if ((await expectErrorsDuring(/404/, () => fetchApiStatus(`/api/boards/${doomed.id}`))) !== 404) problems.push("the deleted board still answers");
  await waitForSavedData(false, `/api/boards/${doomed.id}`);
  await waitForSavedData(false, savedBoardPath);

  await openAndSave(savedBoardUrl, savedBoardPath);
  const sessionCookies = await page.cookies();
  await page.deleteCookie(...sessionCookies);
  if ((await fetchApiStatus("/api/boards")) !== 401) problems.push("without the session cookie the API does not answer 401");
  await waitForSavedData(false, null);
  await page.setCookie(...sessionCookies);

  await openAndSave(savedBoardUrl, savedBoardPath);
  await apiSend("POST", "/auth/register", { email: `other-${unique}@example.com`, name: "Other", password: "correct horse battery" });
  await page.goto(`${baseUrl}/`);
  await page.waitForSelector(".topbar .avatar");
  await waitForSavedData(false, savedBoardPath);
  await page.deleteCookie(...(await page.cookies()));
  await page.setCookie(...sessionCookies);

  await openAndSave(savedBoardUrl, savedBoardPath);
  await openSettingsPage("/settings/preferences");
  await clickText(".settings-page label", "Keep boards for offline reading");
  await waitForSavedData(false, null);
  if ((await page.evaluate(() => localStorage.getItem("lanes-offline-saving"))) !== "off") problems.push("the offline reading switch did not turn off");
  await page.goto(savedBoardUrl);
  await page.waitForSelector(".card-front");
  Object.assign(ctx, { openAndSave });
}, { expects: [/401/] });

export const savedBoardsLost = defineStep("saved-boards-lost", "saved boards lost while offline are dropped when the app is back online, and live when the board is open", ["saved-data-cleared"], async (ctx) => {
  const { apiSend, browser, clickWhenStable, expectErrorsDuring, openAndSave, page, problems, savedBoardUrl, setOffline, unique, waitForSavedData } = ctx;
  const grantor = await browser.createBrowserContext();
  const grantorPage = await grantor.newPage();
  grantorPage.on("pageerror", (error) => problems.push(`grantor pageerror: ${error.message}`));
  await grantorPage.goto(`${baseUrl}/register`);
  await apiSend("POST", "/auth/register", { email: `away-${unique}@example.com`, name: "Away", password: "correct horse battery" }, grantorPage);
  const myId = (await apiSend("GET", "/me")).id;
  // A board of the other user with a card, shared with me as a viewer.
  const shareBoard = async (title) => {
    const shared = await apiSend("POST", "/boards", { title, visibility: "members" }, grantorPage);
    const sharedList = await apiSend("POST", `/boards/${shared.id}/lists`, { title: "Todo" }, grantorPage);
    const sharedCard = await apiSend("POST", `/lists/${sharedList.id}/cards`, { title: `Card of ${title}` }, grantorPage);
    await apiSend("POST", `/boards/${shared.id}/members`, { user_id: myId, role: "viewer" }, grantorPage);
    return { url: `${baseUrl}/b/${shared.id}`, boardId: shared.id, boardPath: `/api/boards/${shared.id}`, cardPath: `/api/cards/${sharedCard.id}` };
  };
  const saveWithItsCard = async (shared) => {
    await openAndSave(shared.url, shared.boardPath);
    // The board's cards render after the menu does.
    await clickWhenStable(".card-front");
    await page.waitForSelector(".card-dialog");
    await waitForSavedData(true, shared.cardPath);
    await page.keyboard.press("Escape");
  };
  await page.evaluate(() => localStorage.setItem("lanes-offline-saving", "on"));
  const lostWhileOffline = await shareBoard("Lost while offline");
  const kept = await shareBoard("Still shared");
  await saveWithItsCard(lostWhileOffline);
  await saveWithItsCard(kept);

  await setOffline(true);
  await apiSend("DELETE", `/boards/${lostWhileOffline.boardId}/members/${myId}`, undefined, grantorPage);
  await setOffline(false);
  await page.goto(`${baseUrl}/`);
  await page.waitForSelector(".topbar .avatar");
  await waitForSavedData(false, lostWhileOffline.boardPath);
  await waitForSavedData(false, lostWhileOffline.cardPath);
  // Only that board goes, not everything the device saved.
  await waitForSavedData(true, kept.boardPath);
  await waitForSavedData(true, kept.cardPath);

  // The live path: the board is open when access ends.
  await expectErrorsDuring(/404/, async () => {
    await page.goto(kept.url);
    await page.waitForSelector(".card-front");
    await page.waitForSelector(".live-status", { hidden: true });
    await apiSend("DELETE", `/boards/${kept.boardId}/members/${myId}`, undefined, grantorPage);
    await page.waitForSelector(".card-front", { hidden: true, timeout: 10000 });
    await waitForSavedData(false, kept.boardPath);
    await waitForSavedData(false, kept.cardPath);
  });
  await grantor.close();
  await page.evaluate(() => localStorage.setItem("lanes-offline-saving", "off"));
  await page.goto(savedBoardUrl);
  await page.waitForSelector(".card-front");
});

export const reconnect = defineStep("reconnect", "reconnect: the page that failed to load reads again, a login that cannot be asked is not a logout, an ended session leads to the login page", ["register"], async (ctx) => {
  const { clickText, email, page, problems, setOffline, typeInto } = ctx;
  await page.evaluate(() => localStorage.setItem("lanes-offline-saving", "off"));
  await page.goto(`${baseUrl}/settings/profile`);
  await page.waitForSelector(".settings-page");
  // A page opened while the server cannot be reached shows an error, and shows the boards once it can again.
  const goHomeInTheApp = () =>
    page.evaluate(() => {
      history.pushState({}, "", "/");
      dispatchEvent(new PopStateEvent("popstate"));
    });
  // Typing into the login page waits until the app has noticed it is online again; its state lags behind the connection.
  const waitUntilOnline = () => page.waitForSelector("html:not([data-offline])", { timeout: 20000 });
  await setOffline(true);
  await goHomeInTheApp();
  await page.waitForSelector(".page-message.form-error");
  await page.waitForSelector("html[data-offline]", { timeout: 10000 });
  await setOffline(false);
  await page.waitForSelector(".home-section", { timeout: 20000 });

  // A page started while the server cannot be reached does not know the login: it neither shows the login page nor loads forever.
  await setOffline(true);
  await page.reload();
  await page.waitForFunction(() => document.querySelector(".page-message")?.textContent.includes("can't be reached"), { timeout: 10000 });
  await page.waitForSelector("html[data-offline]", { timeout: 10000 });
  await setOffline(false);
  await page.waitForSelector(".home-section", { timeout: 20000 });
  if (new URL(page.url()).pathname !== "/") problems.push(`reconnect: the page moved to ${page.url()}`);

  // A /me that answers a JSON 500 is neither a logout nor a dead end: the page asks again by itself.
  // The page's own fetch is wrapped: the service worker's requests are out of reach of request interception.
  await page.evaluateOnNewDocument(() => {
    const realFetch = window.fetch;
    window.fetch = (input, init) =>
      localStorage.getItem("e2e-me-broken") && new URL(new Request(input).url).pathname === "/api/me"
        ? Promise.resolve(new Response('{"error":"internal error"}', { status: 500, headers: { "Content-Type": "application/json" } }))
        : realFetch(input, init);
  });
  await page.evaluate(() => localStorage.setItem("e2e-me-broken", "1"));
  await page.reload();
  await page.waitForFunction(() => document.querySelector(".page-message")?.textContent.includes("can't be reached"), { timeout: 10000 });
  await page.evaluate(() => localStorage.removeItem("e2e-me-broken"));
  await page.waitForSelector(".home-section", { timeout: 20000 });

  // The session ended while the connection was down: the login page, and back to where the user was afterwards.
  await page.goto(`${baseUrl}/settings/profile`);
  await page.waitForSelector(".settings-page");
  await setOffline(true);
  await goHomeInTheApp();
  await page.waitForSelector(".page-message.form-error");
  await page.waitForSelector("html[data-offline]", { timeout: 10000 });
  await page.deleteCookie(...(await page.cookies()));
  await setOffline(false);
  await waitUntilOnline();
  await page.waitForSelector('input[type="email"]', { timeout: 20000 });
  await typeInto('input[type="email"]', email);
  await typeInto('input[type="password"]', "correct horse battery");
  await page.click("button.primary");
  await page.waitForSelector(".home-section", { timeout: 10000 });
  if (new URL(page.url()).pathname !== "/") problems.push(`reconnect: after the login the user is at ${page.url()}, not where they were`);

  // The same after a reload: the page that could not ask /me must show the login page, not the outage message, once the session turns out to be gone.
  const logInAgain = async () => {
    await page.waitForSelector('input[type="email"]', { timeout: 20000 });
    await typeInto('input[type="email"]', email);
    await typeInto('input[type="password"]', "correct horse battery");
    await page.click("button.primary");
  };
  await page.goto(`${baseUrl}/settings/profile`);
  await page.waitForSelector(".settings-page");
  await setOffline(true);
  await page.reload();
  await page.waitForFunction(() => document.querySelector(".page-message")?.textContent.includes("can't be reached"), { timeout: 10000 });
  await page.waitForSelector("html[data-offline]", { timeout: 10000 });
  await page.deleteCookie(...(await page.cookies()));
  await setOffline(false);
  await waitUntilOnline();
  await logInAgain();
  await page.waitForSelector(".settings-page", { timeout: 10000 });

  // A /me answer that is still on its way when the user logs out must not bring the user back.
  await page.goto(`${baseUrl}/settings/profile`);
  await page.waitForSelector(".settings-page");
  await page.evaluate(() => {
    const realFetch = window.fetch;
    window.fetch = (input, init) => {
      const answer = realFetch(input, init);
      if (new URL(typeof input === "string" ? input : input.url, location.href).pathname !== "/api/me" || !window.holdMe) return answer;
      window.meIsHeld = true;
      return new Promise((resolve) => (window.releaseMe = () => answer.then(resolve)));
    };
  });
  await setOffline(true);
  await goHomeInTheApp();
  await page.waitForSelector(".page-message.form-error");
  await page.waitForSelector("html[data-offline]", { timeout: 10000 });
  await page.evaluate(() => (window.holdMe = true));
  await setOffline(false);
  await page.waitForFunction(() => window.meIsHeld, { timeout: 20000 });
  await page.click(".topbar .avatar-button");
  await clickText(".popover .menu-item", "Log out");
  await page.waitForSelector('input[type="email"]');
  await page.evaluate(() => {
    window.holdMe = false;
    window.releaseMe();
  });
  // Kept: the answer must have no effect, which has no moment to wait for; this is the time a wrong effect would take.
  await sleep(500);
  if (!(await page.$('input[type="email"]'))) problems.push("reconnect: a /me answer that came after the logout brought the user back");
  await logInAgain();
  await page.waitForSelector(".home-section", { timeout: 10000 });

  // A read that keeps failing while the server is reachable (the app's own 503, an error page of the web server) is shown as an error and not read in a loop.
  for (const [kind, answer] of [
    ["the app's 503", { body: '{"error":"busy"}', status: 503, type: "application/json" }],
    ["an error page of the web server", { body: "<html>502 Bad Gateway</html>", status: 502, type: "text/html" }],
  ]) {
    await page.goto(`${baseUrl}/settings/profile`);
    await page.waitForSelector(".settings-page");
    await page.evaluate((answer) => {
      const realFetch = window.fetch;
      window.boardReads = 0;
      window.fetch = (input, init) => {
        if (new URL(typeof input === "string" ? input : input.url, location.href).pathname !== "/api/boards") return realFetch(input, init);
        window.boardReads++;
        return Promise.resolve(new Response(answer.body, { status: answer.status, headers: { "Content-Type": answer.type } }));
      };
    }, answer);
    await goHomeInTheApp();
    await page.waitForSelector(".page-message.form-error");
    // Kept: a read loop must not start, which has no moment to wait for; the app's retry delay is a few seconds.
    await sleep(5000);
    const reads = await page.evaluate(() => window.boardReads);
    // Twice is the page's own read and the one the live stream makes when it first opens; a loop would be many more.
    if (reads < 1 || reads > 2) problems.push(`reconnect: ${kind} made the page read the boards ${reads} times, not once or twice`);
  }
  // A 401 whose check of /me meets the web server's error page leaves the login unknown: the user stays.
  await page.goto(`${baseUrl}/settings/profile`);
  await page.waitForSelector(".settings-page");
  await page.evaluate(() => {
    const realFetch = window.fetch;
    window.fetch = (input, init) => {
      const path = new URL(typeof input === "string" ? input : input.url, location.href).pathname;
      if (path === "/api/boards") return Promise.resolve(new Response('{"error":"unauthorized"}', { status: 401, headers: { "Content-Type": "application/json" } }));
      if (path === "/api/me") return Promise.resolve(new Response("<html>502 Bad Gateway</html>", { status: 502, headers: { "Content-Type": "text/html" } }));
      return realFetch(input, init);
    };
  });
  await goHomeInTheApp();
  await page.waitForSelector(".page-message.form-error");
  if (!(await page.$(".topbar .avatar-button"))) problems.push("reconnect: a 401 followed by an error page of the web server logged the user out");
  await page.goto(`${baseUrl}/`);
  await page.waitForSelector(".home-section");
}, { expects: [/401/] });

export const logoutOffline = defineStep("logout-offline", "logout, even offline, clears what the device saved: nothing of the board is left", ["offline-reading"], async (ctx) => {
  const { browser, clickText, page, problems, savedBoardPath, savedBoardUrl, setOffline, waitForSavedData } = ctx;
  await page.evaluate(() => localStorage.setItem("lanes-offline-saving", "on"));
  await page.goto(savedBoardUrl);
  await page.waitForSelector(".card-front");
  // Kept: the worker takes the switch from the first load's message, and nothing in the page shows that it did.
  await sleep(500);
  await page.reload();
  await page.waitForSelector(".card-front");
  await waitForSavedData(true, savedBoardPath);
  await setOffline(true);
  await page.reload();
  await page.waitForSelector(".card-front");
  const otherTab = await browser.newPage();
  await otherTab.goto(savedBoardUrl);
  await otherTab.waitForSelector(".card-front");
  await page.bringToFront();
  await page.click(".topbar .avatar-button");
  await clickText(".popover .menu-item", "Log out");
  const showsLogIn = () => [...document.querySelectorAll(".topbar a")].some((link) => link.textContent === "Log in");
  await page.waitForFunction(showsLogIn);
  await otherTab.waitForFunction(showsLogIn, { timeout: 10000 });
  await otherTab.close();
  await waitForSavedData(false, null);
  // While the logout is pending the worker answers the API itself, even to a request that bypasses the app.
  // The answer must be the worker's own ("Logging out", the server never says that), whatever way /api is spelled.
  for (const path of ["/api/me", "/%61pi/me", "/api//me", "/api/%2e/me"]) {
    const answer = await page.evaluate((path) => fetch(path).then(async (response) => ({ status: response.status, error: (await response.json().catch(() => ({}))).error })), path);
    if (answer.status !== 401 || answer.error !== "Logging out") problems.push(`a pending logout: ${path} answered ${JSON.stringify(answer)}, not the worker's 401`);
  }
  await page.goto(savedBoardUrl);
  await page.waitForFunction(() => document.querySelector("#root")?.textContent.length > 0);
  if (await page.$(".card-front")) problems.push("logged out and offline, the board is still readable");
  await setOffline(false);
  // The logout that could not be sent offline ends the server session as soon as the connection is back.
  await page.waitForFunction(() => localStorage.getItem("lanes-pending-logout") === null, { timeout: 20000 });
  const statusAfterReconnect = await page.evaluate(() => fetch("/api/me").then((response) => response.status));
  if (statusAfterReconnect !== 401) problems.push(`after a logout offline and the reconnect, /api/me answers ${statusAfterReconnect}, not 401`);
}, { expects: [/401/] });
