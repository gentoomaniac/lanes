import assert from "node:assert/strict";
import { test } from "node:test";
import { ApiError, BackendDownError, fromFetch, fromXhr, type HttpResult, settle } from "./httpResult.ts";

// One scenario is what the server (or the network) does; each transport plays it its own way and
// the outcome must be the same. A failure mode handled for one transport only fails here.
type Scenario = { status: number; type?: string; body?: string } | "connection refused" | "connection cut mid-body";

function playFetch(scenario: Scenario): Promise<HttpResult<unknown>> {
  return fromFetch(async () => {
    if (scenario === "connection refused") throw new TypeError("Failed to fetch");
    if (scenario === "connection cut mid-body") {
      const cut = new ReadableStream({ pull: (controller) => controller.error(new TypeError("terminated")) });
      return new Response(cut, { status: 200, headers: { "Content-Type": "application/json" } });
    }
    const empty = scenario.status === 204;
    return new Response(empty ? null : (scenario.body ?? ""), { status: scenario.status, headers: scenario.type ? { "Content-Type": scenario.type } : {} });
  });
}

function playXhr(scenario: Scenario): Promise<HttpResult<unknown>> {
  const request = {
    status: 0,
    statusText: "",
    responseText: "",
    getResponseHeader: (_name: string): string | null => null,
    onload: null as (() => void) | null,
    onerror: null as (() => void) | null,
    onabort: null as (() => void) | null,
    ontimeout: null as (() => void) | null,
  };
  return fromXhr(request, () => {
    if (typeof scenario === "string") return request.onerror?.();
    request.status = scenario.status;
    request.responseText = scenario.body ?? "";
    request.getResponseHeader = () => scenario.type ?? null;
    request.onload?.();
  });
}

const json = "application/json";
const matrix: { name: string; scenario: Scenario; outcome: "data" | "unauthorized" | "failure" | "down"; status?: number; code?: string; reported?: boolean }[] = [
  { name: "a JSON answer", scenario: { status: 200, type: json, body: '{"id":"1"}' }, outcome: "data" },
  { name: "no content", scenario: { status: 204 }, outcome: "data" },
  { name: "a 401", scenario: { status: 401, type: json, body: '{"error":"Not logged in"}' }, outcome: "unauthorized", status: 401 },
  { name: "a JSON 500", scenario: { status: 500, type: json, body: '{"error":"internal","code":"oops"}' }, outcome: "failure", status: 500, code: "oops" },
  { name: "a JSON 503 of the app", scenario: { status: 503, type: json, body: '{"error":"busy"}' }, outcome: "failure", status: 503 },
  { name: "an HTML 500", scenario: { status: 500, type: "text/html", body: "<html>" }, outcome: "failure", status: 500 },
  { name: "an HTML 413", scenario: { status: 413, type: "text/html", body: "<html>" }, outcome: "failure", status: 413 },
  { name: "an HTML 502 of the web server", scenario: { status: 502, type: "text/html", body: "<html>" }, outcome: "down", status: 502, reported: true },
  { name: "a 504 without a type", scenario: { status: 504 }, outcome: "down", status: 504, reported: true },
  { name: "a success with a truncated body", scenario: { status: 200, type: json, body: '{"id":' }, outcome: "failure", status: 0 },
  { name: "a success that is not JSON", scenario: { status: 200, type: "text/html", body: "<html>" }, outcome: "failure", status: 0 },
  { name: "a refused connection", scenario: "connection refused", outcome: "down", status: 0, reported: true },
  { name: "a connection cut mid-body", scenario: "connection cut mid-body", outcome: "down", status: 0, reported: true },
];

for (const transport of [
  { name: "fetch", play: playFetch },
  { name: "XHR", play: playXhr },
]) {
  for (const { name, scenario, outcome, status, code, reported = false } of matrix) {
    test(`${transport.name}: ${name} is ${outcome}`, async () => {
      const result = await transport.play(scenario);
      let reports = 0;
      const settled = () => settle(result, () => reports++);
      if (outcome === "data") {
        settled();
      } else {
        assert.throws(settled, (e) => e instanceof ApiError && e instanceof BackendDownError === (outcome === "down") && e.status === status && e.code === code);
        assert.equal(result.kind, outcome === "down" ? "unavailable" : outcome);
      }
      assert.equal(reports, reported ? 1 : 0);
    });
  }
}

test("only a 401 is unauthorized", async () => {
  for (const status of [400, 403, 500, 502]) {
    const result = await playFetch({ status, type: json, body: "{}" });
    assert.notEqual(result.kind, "unauthorized", `status ${status}`);
  }
});

test("the server's message and the 413 text come through", async () => {
  const withMessage = await playXhr({ status: 400, type: json, body: '{"error":"title is required"}' });
  assert.throws(() => settle(withMessage, () => {}), { message: "title is required" });
  const tooLarge = await playXhr({ status: 413, type: "text/html", body: "<html>" });
  assert.throws(() => settle(tooLarge, () => {}), { message: "The file is too large." });
});

test("a download is the text of the answer, errors are still read as JSON", async () => {
  const file = '{"format": "x",\n  "complete": true}\n';
  const download = await fromFetch<string>(async () => new Response(file, { status: 200, headers: { "Content-Type": "application/json" } }), true);
  assert.deepEqual(download, { kind: "success", data: file });
  const refused = await fromFetch<string>(async () => new Response('{"error":"busy","code":"x"}', { status: 429, headers: { "Content-Type": json } }), true);
  assert.equal(refused.kind, "failure");
  assert.throws(
    () => settle(refused, () => {}),
    (e) => e instanceof ApiError && e.status === 429 && e.code === "x",
  );
});
