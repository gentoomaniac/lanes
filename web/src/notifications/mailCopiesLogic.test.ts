// Run with `npm test`.
import assert from "node:assert/strict";
import { test } from "node:test";
import { completeConfirmation, confirmationNotice, confirmPurpose, isConfirmationSent, mailCopyState, turnOnPatch } from "./mailCopiesLogic.ts";
import type { NotificationSettings } from "./types.ts";

const base = { mail_available: true, mail_notifications: false, mail_confirmed: true, mail_refused: false } as NotificationSettings;

test("the state of the copies follows what the server says", () => {
  assert.equal(mailCopyState({ ...base, mail_available: false }), "unavailable");
  assert.equal(mailCopyState({ ...base, mail_notifications: true }), "on");
  assert.equal(mailCopyState({ ...base, mail_confirmed: false }), "unconfirmed");
  assert.equal(mailCopyState({ ...base, mail_refused: true, mail_confirmed: true }), "refused");
  assert.equal(mailCopyState(base), "off");
});

test("the link of the summary turns on the summary and any other link the copies", () => {
  assert.equal(confirmPurpose("summary"), "summary");
  assert.equal(confirmPurpose("mail-copies"), "copies");
  assert.equal(confirmPurpose(null), "copies");
  assert.equal(confirmPurpose("anything else"), "copies");
  assert.deepEqual(turnOnPatch("summary"), { daily_summary: true });
  assert.deepEqual(turnOnPatch("copies"), { mail_notifications: true });
  assert.match(confirmationNotice("summary", true), /summary email is on/);
  assert.match(confirmationNotice("copies", false), /Turn mail copies on/);
});

test("only a 409 means that the confirmation was mailed", () => {
  assert.equal(isConfirmationSent({ status: 409 }), true);
  assert.equal(isConfirmationSent({ status: 403 }), false);
  assert.equal(isConfirmationSent(new Error("no status")), false);
  assert.equal(isConfirmationSent(null), false);
});

test("the link confirms the address, then turns the copies on", async () => {
  const calls: string[] = [];
  const outcome = await completeConfirmation("token-1", {
    confirm: async (token) => void calls.push(`confirm ${token}`),
    turnOn: async () => {
      calls.push("turn on");
      return { ...base, mail_notifications: true };
    },
  });
  assert.deepEqual(calls, ["confirm token-1", "turn on"]);
  assert.equal(outcome.kind, "on");
});

test("a link that does not work turns nothing on", async () => {
  const failure = new Error("this confirmation link is invalid or has expired");
  let hasTurnedOn = false;
  const outcome = await completeConfirmation("old", {
    confirm: async () => {
      throw failure;
    },
    turnOn: async () => {
      hasTurnedOn = true;
      return base;
    },
  });
  assert.deepEqual(outcome, { kind: "failed", error: failure });
  assert.equal(hasTurnedOn, false);
});

test("a confirmed address is reported even when turning the copies on fails", async () => {
  const failure = new Error("busy");
  const outcome = await completeConfirmation("t", {
    confirm: async () => {},
    turnOn: async () => {
      throw failure;
    },
  });
  assert.deepEqual(outcome, { kind: "confirmed", error: failure });
});
