import assert from "node:assert/strict";
import { test } from "node:test";
import { boardPath, boardSettingsPath, canonicalBoardPath, cardPath, memberCardPath, SHORT_REF } from "./paths.ts";

const board = { id: "11111111-1111-1111-1111-111111111111", slug: "LT" };
const card = { id: "22222222-2222-2222-2222-222222222222", number: 42 };

test("people with a role get the slug address, readers and visitors the ids", () => {
  assert.equal(boardPath(board, "viewer"), "/b/LT");
  assert.equal(cardPath(board, card, "editor"), "/b/LT/42");
  assert.equal(boardPath(board, "reader"), `/b/${board.id}`);
  assert.equal(cardPath(board, card, "reader"), `/b/${board.id}/c/${card.id}`);
  assert.equal(boardPath(board, undefined), `/b/${board.id}`);
});

test("the board settings addresses live under the board", () => {
  assert.equal(boardSettingsPath(board, "owner"), "/b/LT/settings");
  assert.equal(boardSettingsPath(board, "owner", "people"), "/b/LT/settings/people");
});

test("a reference becomes the slug address of its card", () => {
  assert.equal(memberCardPath("LT-42"), "/b/LT/42");
});

test("the short form is a slug, a dash and digits, in any case", () => {
  assert.deepEqual(SHORT_REF.exec("lt-42")?.slice(1), ["lt", "42"]);
  assert.equal(SHORT_REF.test("login"), false);
  assert.equal(SHORT_REF.test("forgot-password"), false);
  assert.equal(SHORT_REF.test("L-42"), false);
  assert.equal(SHORT_REF.test("LT-42x"), false);
});

test("an id address of a member becomes the slug address, keeping the rest", () => {
  assert.equal(canonicalBoardPath(`/b/${board.id}`, board, []), "/b/LT");
  assert.equal(canonicalBoardPath(`/b/${board.id}/settings/people`, board, []), "/b/LT/settings/people");
  assert.equal(canonicalBoardPath("/b/lt", board, []), "/b/LT");
  assert.equal(canonicalBoardPath("/b/OLD/42", board, []), "/b/LT/42");
});

test("a card by id or by /c/<number> becomes /<number>", () => {
  assert.equal(canonicalBoardPath(`/b/${board.id}/c/${card.id}`, board, [card]), "/b/LT/42");
  assert.equal(canonicalBoardPath("/b/LT/c/7", board, []), "/b/LT/7");
});

test("a card that is not in the board view stays addressed by id", () => {
  assert.equal(canonicalBoardPath(`/b/${board.id}/c/${card.id}`, board, []), `/b/LT/c/${card.id}`);
});

test("an address that is already canonical or no board address stays as it is", () => {
  assert.equal(canonicalBoardPath("/b/LT/42", board, [card]), "/b/LT/42");
  assert.equal(canonicalBoardPath("/inbox/c/x", board, []), "/inbox/c/x");
});
