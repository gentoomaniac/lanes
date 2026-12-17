import assert from "node:assert/strict";
import { test } from "node:test";
import type { DeliveryCounts } from "../types.ts";
import { deliveriesText, loginsText } from "./overviewNumbers.ts";

test("logins read as successes and failures", () => {
  assert.equal(loginsText(3, 1), "3 ok, 1 failed");
});

test("deliveries show the window asked for", () => {
  const counts: DeliveryCounts = {
    sent: { last_24h: 1, last_7d: 5 },
    failed: { last_24h: 0, last_7d: 2 },
    dropped: { last_24h: 0, last_7d: 0 },
  };
  assert.equal(deliveriesText(counts, "last_24h"), "1 sent, 0 failed, 0 dropped");
  assert.equal(deliveriesText(counts, "last_7d"), "5 sent, 2 failed, 0 dropped");
});
