// What the smoke test builds its pages and mocked answers from.
import { createServer } from "node:http";
import { crc32, deflateSync } from "node:zlib";

/** A PNG of one colour fading to white: the picture of the test pages. */
function gradientPng(width, height, [red, green, blue]) {
  const chunk = (type, data) => {
    const body = Buffer.concat([Buffer.from(type), data]);
    const size = Buffer.alloc(4);
    size.writeUInt32BE(data.length);
    const checksum = Buffer.alloc(4);
    checksum.writeUInt32BE(crc32(body));
    return Buffer.concat([size, body, checksum]);
  };
  const header = Buffer.alloc(13);
  header.writeUInt32BE(width, 0);
  header.writeUInt32BE(height, 4);
  header.set([8, 2, 0, 0, 0], 8); // 8 bits, RGB
  const rows = Buffer.alloc((width * 3 + 1) * height);
  for (let y = 0; y < height; y++) {
    const fade = y / height;
    for (let x = 0; x < width; x++) {
      const offset = y * (width * 3 + 1) + 1 + x * 3;
      rows.set([red + (255 - red) * fade, green + (255 - green) * fade, blue + (255 - blue) * fade], offset);
    }
  }
  return Buffer.concat([Buffer.from([137, 80, 78, 71, 13, 10, 26, 10]), chunk("IHDR", header), chunk("IDAT", deflateSync(rows)), chunk("IEND", Buffer.alloc(0))]);
}

/** A web page on 127.0.0.1 with Open Graph tags, for the link previews (the e2e build of the server may fetch from exactly this address). */
export async function startPreviewSite() {
  const pages = {
    "/mandarin-duck": { title: "Mandarin Duck", description: "A very colourful duck from East Asia.", site: "Birdshop", colour: [200, 90, 30] },
    "/keyboard": { title: "The split keyboard", description: "An ergonomic keyboard with a tenting kit.", site: "Keys", colour: [40, 90, 200] },
  };
  const server = createServer((request, response) => {
    const found = pages[request.url];
    if (request.url.startsWith("/photo")) {
      response.writeHead(200, { "Content-Type": "image/png" }).end(gradientPng(640, 360, pages[`/${request.url.slice(7, -4)}`].colour));
    } else if (found) {
      response.writeHead(200, { "Content-Type": "text/html" });
      response.end(`<!doctype html><html><head><title>${found.title} - ${found.site}</title>
        <meta property="og:title" content="${found.title}"><meta property="og:description" content="${found.description}">
        <meta property="og:site_name" content="${found.site}"><meta property="og:image" content="/photo-${request.url.slice(1)}.png"></head><body></body></html>`);
    } else {
      response.writeHead(404).end();
    }
  });
  // run.sh gives the port: the server was built to fetch from exactly this address and no other local one.
  await new Promise((resolve) => server.listen(Number(process.env.PREVIEW_PORT), "127.0.0.1", resolve));
  return { url: `http://127.0.0.1:${server.address().port}`, close: () => server.close() };
}

export const FAKE_TRELLO_BOARDS = [
  { id: "65a000000000000000000001", name: "Website Relaunch", workspace_id: "w1", workspace_name: "Acme Marketing", last_activity: "2026-12-01T10:00:00Z", closed: false, imported_board_id: null },
  { id: "65a000000000000000000002", name: "Content calendar with a rather long name that has to wrap on phones", workspace_id: "w1", workspace_name: "Acme Marketing", last_activity: "2026-11-20T10:00:00Z", closed: false, imported_board_id: null },
  { id: "65a000000000000000000003", name: "Hiring 2025", workspace_id: "w1", workspace_name: "Acme Marketing", last_activity: "2025-06-01T10:00:00Z", closed: true, imported_board_id: null },
  { id: "65a000000000000000000004", name: "Roadmap", workspace_id: "w2", workspace_name: "Platform team", last_activity: "2026-12-10T10:00:00Z", closed: false, imported_board_id: "00000000-0000-4000-8000-000000000001" },
  { id: "65a000000000000000000005", name: "Groceries", workspace_id: null, workspace_name: null, last_activity: null, closed: false, imported_board_id: null },
];

/** An account import as the API shows it while it is queued or running, and when it ended with one failed board. */
export const fakeImportView = (phase) => {
  const isEnded = phase === "done";
  const isQueued = phase === "queued";
  return {
    id: "00000000-0000-4000-8000-0000000000aa",
    status: isEnded ? "done_with_errors" : phase,
    queue_position: isQueued ? 2 : undefined,
    error: isEnded ? "1 of 3 boards could not be imported." : undefined,
    started_at: new Date().toISOString(),
    finished_at: isEnded ? new Date().toISOString() : null,
    cards_done: isQueued ? 0 : isEnded ? 31 : 12,
    files_done: isQueued ? 0 : isEnded ? 7 : 3,
    boards_total: 3,
    boards_done: isQueued ? 0 : isEnded ? 3 : 1,
    boards: [
      { trello_id: "65a000000000000000000001", team_id: null, name: "Website Relaunch", state: isQueued ? "pending" : "done", board_id: isQueued ? null : "00000000-0000-4000-8000-000000000002", cards: isQueued ? 0 : 12, files: isQueued ? 0 : 3, warnings: isQueued ? [] : ["Board \"Website Relaunch\": the photo background could not be copied; it is replaced by a gradient."] },
      { trello_id: "65a000000000000000000002", team_id: null, name: "Content calendar", state: isQueued ? "pending" : isEnded ? "done" : "running", board_id: isEnded ? "00000000-0000-4000-8000-000000000003" : null, cards: isEnded ? 19 : 0, files: isEnded ? 4 : 0, warnings: isEnded ? ["2 files are larger than the upload limit (25 MB) or than what this import or the server may still download, and stay links in the card descriptions."] : [] },
      isEnded
        ? { trello_id: "65a000000000000000000005", team_id: null, name: "Groceries", state: "failed", board_id: null, cards: 0, files: 0, warnings: [], error: "Could not read the board from Trello." }
        : { trello_id: "65a000000000000000000005", team_id: null, name: "Groceries", state: "pending", board_id: null, cards: 0, files: 0, warnings: [] },
    ],
  };
};
