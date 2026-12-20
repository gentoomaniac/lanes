// k6 scenario of the Lanes load test (docs/load-test.md). Environment:
//   BASE_URL    address of the server, no trailing slash
//   USERS_FILE  users.json written by the seeder
//   STAGES      the ramp as "duration:users,..." (the same string drives the SSE holder)
//
// Virtual user n is the seeded person n (0-based), so the SSE holder, which keeps that person's
// event streams open, matches the person who clicks here. Every tenth person is an agent: it
// uses its API token against /mcp instead of the web routes.
import http from "k6/http";
import { sleep } from "k6";
import { SharedArray } from "k6/data";
import { Rate } from "k6/metrics";
import exec from "k6/execution";

const BASE = __ENV.BASE_URL;
const people = new SharedArray("people", () => JSON.parse(open(__ENV.USERS_FILE)));
const stages = __ENV.STAGES.split(",").map((stage) => {
  const [duration, users] = stage.split(":");
  return { seconds: parseDuration(duration), users: Number(users) };
});

function parseDuration(text) {
  const unit = text.slice(-1);
  return Number(text.slice(0, -1)) * (unit === "m" ? 60 : 1);
}

// Route names are short keys, because the tag value ends up in the name of a threshold. The
// table in docs/load-test.md says which request each one is.
const webRoutes = [
  "me", "boards", "unread", "channels", "board", "card", "comments", "move", "comment", "chat.list",
  "chat.post", "search", "notifications", "card.patch", "card.create", "item.toggle", "my.cards", "my.activity",
];
const mcpTools = [
  "list_boards", "get_board", "get_card", "search_cards", "add_comment", "move_card", "post_chat_message",
  "list_notifications",
];
const routes = webRoutes.concat(mcpTools.map((tool) => "mcp." + tool));

// The tier is the number of users of the stage that holds a level; the ramps in between are
// tagged "ramp" and left out of the tables, since their load is not steady.
const holdTiers = [...new Set(stages.filter((stage, i) => i > 0 && stage.users === stages[i - 1].users).map((stage) => stage.users))];

export const options = {
  scenarios: {
    people: {
      executor: "ramping-vus",
      startVUs: 0,
      stages: stages.map((stage) => ({ duration: stage.seconds + "s", target: stage.users })),
      gracefulRampDown: "10s",
    },
  },
  // No url tag: every id in a path would make a time series of its own, a hundred thousand of them.
  systemTags: ["status", "method", "scenario", "error", "error_code"],
  summaryTrendStats: ["med", "p(95)", "p(99)", "max", "count"],
  thresholds: thresholds(),
};

// Thresholds that never fail: k6 only reports the percentiles of a tagged part of a metric when
// a threshold names it.
function thresholds() {
  const result = {};
  for (const route of routes) {
    for (const tier of holdTiers) {
      const tags = `{route:${route},tier:${tier}}`;
      result["http_req_duration" + tags] = ["max>=0"];
      result["http_req_waiting" + tags] = ["max>=0"];
      result["http_req_receiving" + tags] = ["max>=0"];
      result["http_req_failed" + tags] = ["rate>=0"];
      if (route.startsWith("mcp.")) result["mcp_tool_failed" + tags] = ["rate>=0"];
    }
  }
  return result;
}

function currentTier() {
  const elapsed = (Date.now() - exec.scenario.startTime) / 1000;
  let start = 0;
  for (let i = 0; i < stages.length; i++) {
    if (elapsed < start + stages[i].seconds) {
      const isHold = i > 0 && stages[i].users === stages[i - 1].users;
      return isHold ? String(stages[i].users) : "ramp";
    }
    start += stages[i].seconds;
  }
  return "ramp";
}

// An MCP tool that fails answers 200 with isError, which the HTTP failure rate does not see.
const toolFailed = new Rate("mcp_tool_failed");
const succeeded = http.expectedStatuses({ min: 200, max: 299 });
const words = "login signup invoice dashboard export import billing mobile search filter report payment onboarding settings webhook upload backup email notification profile permission timeline calendar sprint release roadmap budget contract audit migration cache latency pipeline deploy review design prototype feedback survey pricing support ticket refund shipping inventory vendor hiring training holiday travel meeting agenda minutes policy security incident monitoring alert".split(" ");

function pick(list) {
  return list[Math.floor(Math.random() * list.length)];
}

function sentence(count) {
  return Array.from({ length: count }, () => pick(words)).join(" ");
}

// What this virtual user knows, the way a browser tab would: the boards it was shown, and the
// board it works on with its lists and cards.
const mind = { boards: [], channels: [], board: null, card: null };

function call(route, method, path, body, headers) {
  const params = { tags: { route, tier: currentTier() }, headers: headers || {}, responseCallback: succeeded };
  let payload = null;
  if (body !== undefined) {
    payload = JSON.stringify(body);
    params.headers["Content-Type"] = "application/json";
  }
  const response = http.request(method, BASE + path, payload, params);
  if (response.status < 200 || response.status > 299) logFailure(route, response);
  return response;
}

// The first few failures of every virtual user go to the log, which shows what kind of failures
// the error rate is made of (docs/load-test.md).
let failuresLogged = 0;
function logFailure(route, response) {
  if (failuresLogged++ < 3) console.error(`FAIL ${route} ${response.status} ${String(response.body).slice(0, 100)}`);
}

function sessionHeaders(person) {
  return { Cookie: "lanes_session=" + person.session, "X-Requested-With": "lanes" };
}

export default function () {
  const person = people[(exec.vu.idInTest - 1) % people.length];
  const isAgent = Boolean(person.token);
  if (isAgent) {
    agentStep(person);
    sleep(2 + Math.random() * 6);
  } else {
    personStep(sessionHeaders(person));
    sleep(3 + Math.random() * 7);
  }
}

// ---------------------------------------------------------------- people in the web app

function personStep(headers) {
  if (mind.boards.length === 0) {
    openApp(headers);
    return;
  }
  // Somebody who may only read does not try to write (the buttons are not there).
  const writes = mind.board !== null && mind.board.canWrite;
  const roll = writes ? Math.random() * 100 : Math.random() * 46;
  if (roll < 18) openBoard(headers, pick(mind.boards).id);
  else if (roll < 46) openCard(headers);
  else if (roll < 54) moveCard(headers);
  else if (roll < 61) postComment(headers);
  else if (roll < 68) readChat(headers);
  else if (roll < 73) postChat(headers);
  else if (roll < 81) search(headers);
  else if (roll < 86) call("notifications", "GET", "/api/notifications?limit=30", undefined, headers);
  else if (roll < 90) patchCard(headers);
  else if (roll < 93) createCard(headers);
  else if (roll < 95) toggleChecklistItem(headers);
  else if (roll < 98) call("my.cards", "GET", "/api/me/cards?scope=all", undefined, headers);
  else call("my.activity", "GET", "/api/me/activity?limit=30", undefined, headers);
}

// What a browser does on a fresh load: who am I, my boards, unread counts, chat channels, then
// the board that was open last.
function openApp(headers) {
  call("me", "GET", "/api/me", undefined, headers);
  const response = call("boards", "GET", "/api/boards", undefined, headers);
  call("unread", "GET", "/api/notifications/unread-count", undefined, headers);
  const channels = call("channels", "GET", "/api/chat/channels", undefined, headers);
  if (response.status === 200) {
    const groups = response.json();
    mind.boards = [].concat(groups.personal, groups.teams, groups.shared).filter(Boolean).flatMap((entry) => (entry.boards ? entry.boards : [entry]));
  }
  if (channels.status === 200) mind.channels = channels.json();
  if (mind.boards.length > 0) openBoard(headers, mind.boards[0].id);
}

function openBoard(headers, boardId) {
  const response = call("board", "GET", "/api/boards/" + boardId, undefined, headers);
  if (response.status === 200) {
    const board = response.json();
    mind.board = {
      id: boardId, lists: board.lists, cards: board.cards.filter((card) => !card.archived),
      canWrite: board.my_role === "owner" || board.my_role === "editor",
    };
  }
}

function anyCard() {
  if (mind.board === null || mind.board.cards.length === 0) return null;
  return pick(mind.board.cards);
}

function openCard(headers) {
  const card = anyCard();
  if (card === null) return openBoard(headers, mind.boards[0].id);
  const response = call("card", "GET", "/api/cards/" + card.id, undefined, headers);
  if (response.status === 200) mind.card = response.json();
  if (card.comment_count > 0 && Math.random() < 0.5) call("comments", "GET", `/api/cards/${card.id}/comments?limit=50`, undefined, headers);
}

function moveCard(headers) {
  const card = anyCard();
  if (card === null || mind.board.lists.length < 2) return;
  const list = pick(mind.board.lists);
  call("move", "POST", `/api/cards/${card.id}/move`, { list_id: list.id, index: 0 }, headers);
  card.list_id = list.id;
}

function postComment(headers) {
  const card = anyCard();
  if (card !== null) call("comment", "POST", `/api/cards/${card.id}/comments`, { body: sentence(12) + "." }, headers);
}

function readChat(headers) {
  const channel = pick(mind.channels.length > 0 ? mind.channels : [null]);
  if (channel !== null) call("chat.list", "GET", `/api/chat/channels/${channel.id}/messages?limit=50`, undefined, headers);
}

function postChat(headers) {
  const writable = mind.channels.filter((channel) => channel.can_write);
  if (writable.length > 0) call("chat.post", "POST", `/api/chat/channels/${pick(writable).id}/messages`, { body: sentence(8) }, headers);
}

function search(headers) {
  call("search", "GET", "/api/search?q=" + pick(words), undefined, headers);
}

function patchCard(headers) {
  const card = anyCard();
  if (card !== null) call("card.patch", "PATCH", "/api/cards/" + card.id, { title: sentence(4) }, headers);
}

function createCard(headers) {
  if (mind.board === null || mind.board.lists.length === 0) return;
  call("card.create", "POST", `/api/lists/${pick(mind.board.lists).id}/cards`, { title: sentence(5) }, headers);
}

function toggleChecklistItem(headers) {
  const items = mind.card && mind.card.checklists ? mind.card.checklists.flatMap((checklist) => checklist.items || []) : [];
  if (items.length > 0) call("item.toggle", "PATCH", "/api/checklist-items/" + pick(items).id, { done: Math.random() < 0.5 }, headers);
}

// ---------------------------------------------------------------- agents on /mcp

// readOnly holds the boards where a write failed: an agent does not try those again.
const agent = { boards: [], board: null, readOnly: new Set() };

function tool(name, args, token) {
  const body = { jsonrpc: "2.0", id: 1, method: "tools/call", params: { name, arguments: args } };
  const headers = { Authorization: "Bearer " + token, Accept: "application/json, text/event-stream" };
  const response = call("mcp." + name, "POST", "/mcp", body, headers);
  const result = response.status === 200 ? response.json().result : null;
  const failed = !result || Boolean(result.isError);
  toolFailed.add(failed, { route: "mcp." + name, tier: currentTier() });
  if (failed) return null;
  try {
    return JSON.parse(result.content[0].text);
  } catch (error) {
    return null;
  }
}

function agentStep(person) {
  const token = person.token;
  if (agent.boards.length === 0) {
    const listed = tool("list_boards", {}, token);
    if (listed) agent.boards = listed.boards;
    return;
  }
  const cards = agent.board ? agent.board.lists.flatMap((list) => list.cards || []) : [];
  const writes = agent.board !== null && !agent.readOnly.has(agent.board.id);
  // Reads are the first 66 of 100 points of the roll; an agent that was refused on a board
  // keeps to them there.
  const roll = writes ? Math.random() * 100 : Math.random() * 66;
  if (agent.board === null || roll < 18) {
    const board = tool("get_board", { board: pick(agent.boards).id }, token);
    if (board) agent.board = board;
  } else if (roll < 45) {
    if (cards.length > 0) tool("get_card", { card_id: pick(cards).id }, token);
  } else if (roll < 58) tool("search_cards", { query: pick(words), limit: 20 }, token);
  else if (roll < 63) tool("list_notifications", { limit: 20 }, token);
  else if (roll < 66) tool("list_boards", {}, token);
  else if (cards.length > 0 && roll < 80) writeOrMarkReadOnly(tool("add_comment", { card_id: pick(cards).id, body: sentence(15) }, token));
  else if (cards.length > 0 && roll < 92) writeOrMarkReadOnly(tool("move_card", { card_id: pick(cards).id, list: pick(agent.board.lists).id }, token));
  else writeOrMarkReadOnly(tool("post_chat_message", { board: agent.board.id, body: sentence(10) }, token));
}

function writeOrMarkReadOnly(answer) {
  if (answer === null) agent.readOnly.add(agent.board.id);
}

// ---------------------------------------------------------------- summary

const dir = __ENV.RESULT_DIR || "/results";

// One row per route and tier: count, p50, p95, p99, max in ms, the p50 and p95 of the time to first
// byte (waiting) and of the delivery of the body (receiving), and the share of failed requests.
export function handleSummary(data) {
  const rows = [];
  for (const route of routes) {
    for (const tier of holdTiers) {
      const tags = `{route:${route},tier:${tier}}`;
      const duration = data.metrics["http_req_duration" + tags];
      const waiting = data.metrics["http_req_waiting" + tags];
      const receiving = data.metrics["http_req_receiving" + tags];
      const failed = data.metrics["http_req_failed" + tags];
      const toolFailures = data.metrics["mcp_tool_failed" + tags];
      if (!duration || duration.values.count === 0) continue;
      rows.push({
        route, tier: String(tier), count: duration.values.count, p50: duration.values.med, p95: duration.values["p(95)"],
        p99: duration.values["p(99)"], max: duration.values.max,
        waitingP50: waiting?.values.med, waitingP95: waiting?.values["p(95)"],
        receivingP50: receiving?.values.med, receivingP95: receiving?.values["p(95)"], failed: Math.max(failed ? failed.values.rate : 0, toolFailures ? toolFailures.values.rate : 0),
      });
    }
  }
  const totals = {};
  for (const name of ["http_reqs", "http_req_failed", "http_req_duration", "iterations", "vus_max"]) {
    totals[name] = data.metrics[name] ? data.metrics[name].values : null;
  }
  return { [dir + "/k6-rows.json"]: JSON.stringify({ rows, totals }, null, 1) };
}
