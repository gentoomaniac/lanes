import assert from "node:assert/strict";
import { test } from "node:test";
import { boardSegmentOf, cardAddressOf, cardIdPath, cardLookupPath, movedCardPath, type CardAddress } from "./cardRef.ts";

const OLD_BOARD = "11111111-1111-4111-8111-111111111111";
const NEW_BOARD = "22222222-2222-4222-8222-222222222222";
const CARD = "33333333-3333-4333-8333-333333333333";

// What a person who may read the card on its new board SL gets for each way to write the old address.
const onNewBoard = { board_id: NEW_BOARD, slug: "SL", card: { id: CARD } };
const cardOnNewBoard = { board_id: NEW_BOARD, id: CARD };

test("every form of a card address is told from its path", () => {
  assert.deepEqual(cardAddressOf("/b/LT/149"), { form: "slug-number", segment: "LT", number: "149" });
  assert.deepEqual(cardAddressOf("/b/lt/c/149"), { form: "slug-number", segment: "lt", number: "149" });
  assert.deepEqual(cardAddressOf(`/b/${OLD_BOARD}/149`), { form: "id-number", boardId: OLD_BOARD, number: "149" });
  assert.deepEqual(cardAddressOf(`/b/${OLD_BOARD}/c/149`), { form: "id-number", boardId: OLD_BOARD, number: "149" });
  assert.deepEqual(cardAddressOf(`/b/${OLD_BOARD}/c/${CARD}`), { form: "id-card", boardId: OLD_BOARD, cardId: CARD });
});

test("an address without a card is not looked up", () => {
  for (const path of ["/b/LT", "/b/LT/", `/b/${OLD_BOARD}`, "/b/LT/settings", "/b/LT/settings/members", `/b/${OLD_BOARD}/${CARD}`, `/b/LT/c/${CARD}`, "/inbox/c/1", "/LT-149"]) {
    assert.equal(cardAddressOf(path), null, path);
  }
});

test("each form asks the server the question that tells where the card is", () => {
  assert.equal(cardLookupPath({ form: "slug-number", segment: "LT", number: "149" }), "/refs/LT-149");
  assert.equal(cardLookupPath({ form: "id-number", boardId: OLD_BOARD, number: "149" }), `/refs/149?board_id=${OLD_BOARD}`);
  assert.equal(cardLookupPath({ form: "id-card", boardId: OLD_BOARD, cardId: CARD }), `/cards/${CARD}`);
  assert.equal(boardSegmentOf("/b/LT/149"), "LT");
  assert.equal(boardSegmentOf(`/b/${OLD_BOARD}/c/${CARD}`), OLD_BOARD);
  assert.equal(boardSegmentOf("/b/LT"), "LT");
  assert.equal(boardSegmentOf("/b/LT/settings/people"), "LT");
  assert.equal(boardSegmentOf("/inbox"), null);
});

test("a reader of the new board only is taken to the card by every form of the old address", () => {
  const forms: [CardAddress, Parameters<typeof movedCardPath>[1]][] = [
    [{ form: "slug-number", segment: "LT", number: "149" }, onNewBoard],
    [{ form: "slug-number", segment: "lt", number: "149" }, onNewBoard],
    [{ form: "id-number", boardId: OLD_BOARD, number: "149" }, onNewBoard],
    [{ form: "id-card", boardId: OLD_BOARD, cardId: CARD }, cardOnNewBoard],
  ];
  for (const [address, found] of forms) assert.equal(movedCardPath(address, found), cardIdPath(NEW_BOARD, CARD), JSON.stringify(address));
  assert.equal(cardIdPath(NEW_BOARD, CARD), `/b/${NEW_BOARD}/c/${CARD}`);
});

test("an address of the board the card is on stays as it is, in any case of the slug", () => {
  assert.equal(movedCardPath({ form: "slug-number", segment: "sl", number: "123" }, onNewBoard), null);
  assert.equal(movedCardPath({ form: "id-number", boardId: NEW_BOARD, number: "123" }, onNewBoard), null);
  assert.equal(movedCardPath({ form: "id-card", boardId: NEW_BOARD, cardId: CARD }, cardOnNewBoard), null);
});

test("an answer without a card has nowhere to go", () => {
  assert.equal(movedCardPath({ form: "slug-number", segment: "LT", number: "1" }, { board_id: NEW_BOARD, slug: "SL", card: null }), null);
});
