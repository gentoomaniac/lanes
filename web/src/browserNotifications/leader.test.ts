// Run with `npm test`.
import assert from "node:assert/strict";
import { test } from "node:test";
import { electLeader } from "./leader.ts";

/** The part of navigator.locks that electLeader uses: one exclusive lock, first come first served. */
function fakeLocks() {
  let queue: Promise<unknown> = Promise.resolve();
  return {
    request(_name: string, options: { signal: AbortSignal }, callback: () => Promise<void>): Promise<void> {
      const granted = queue.then(() => {
        if (options.signal.aborted) throw new DOMException("aborted", "AbortError");
        return callback();
      });
      queue = granted.catch(() => {});
      return granted;
    },
  } as unknown as LockManager;
}

const settle = () => new Promise((resolve) => setTimeout(resolve, 0));

test("the first tab leads and the next takes over when it stops", async () => {
  const locks = fakeLocks();
  const events: string[] = [];
  const stopFirst = electLeader(locks, (isLeader) => events.push(`first ${isLeader}`));
  const stopSecond = electLeader(locks, (isLeader) => events.push(`second ${isLeader}`));
  await settle();
  assert.deepEqual(events, ["first true"]);

  stopFirst();
  await settle();
  assert.deepEqual(events, ["first true", "first false", "second true"]);

  stopSecond();
  await settle();
  assert.deepEqual(events.slice(3), ["second false"]);
});

test("a tab that stops while waiting never leads", async () => {
  const locks = fakeLocks();
  const events: string[] = [];
  const stopFirst = electLeader(locks, (isLeader) => events.push(`first ${isLeader}`));
  const stopSecond = electLeader(locks, (isLeader) => events.push(`second ${isLeader}`));
  await settle();
  stopSecond();
  stopFirst();
  await settle();
  assert.deepEqual(events, ["first true", "first false"]);
});

test("without Web Locks nobody leads", () => {
  const events: boolean[] = [];
  electLeader(undefined, (isLeader) => events.push(isLeader))();
  assert.deepEqual(events, []);
});
