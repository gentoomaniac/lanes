import assert from "node:assert/strict";
import { test } from "node:test";
import { isGatewayError, isTransportFailure } from "./gateway.ts";

test("a body cut off is a transport failure, a body that is not JSON is not", async () => {
  assert.equal(isTransportFailure(new TypeError("terminated")), true);
  const readFailure = await new Response("<html>").json().catch((error) => error);
  assert.equal(isTransportFailure(readFailure), false);
});

const answer = (status: number, type?: string) => new Response("x", { status, headers: type ? { "Content-Type": type } : {} });

test("the web server's error page is a gateway error", () => {
  assert.equal(isGatewayError(answer(502, "text/html")), true);
  assert.equal(isGatewayError(answer(504)), true);
});

test("the app's own JSON errors and other statuses are not", () => {
  assert.equal(isGatewayError(answer(503, "application/json")), false);
  assert.equal(isGatewayError(answer(500, "text/html")), false);
  assert.equal(isGatewayError(answer(200, "text/html")), false);
});
