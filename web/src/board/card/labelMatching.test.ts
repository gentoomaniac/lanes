import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";
import type { CardLink, LinkType } from "../../types.ts";
import { linkChangesOfMove, matchLabels } from "./labelMatching.ts";

// The cases of the server's matchLabels (pkg/api/card_move_labels_internal_test.go): the preview
// of the dialog must say what the server will do.
const fixture = JSON.parse(readFileSync(new URL("../../../../pkg/api/testdata/label_matching.json", import.meta.url), "utf8"));

test("the label preview follows the cases shared with the server", () => {
  assert.ok(fixture.cases.length > 0);
  for (const c of fixture.cases) {
    assert.deepEqual(matchLabels(c.source, c.target, c.limit), { keep: c.keep, carried: c.carried, dropped: c.dropped }, c.name);
  }
});

const type = (id: string, board: string | null, outward: string, fields: Partial<LinkType> = {}): LinkType => ({
  id,
  board_id: board,
  outward_name: outward,
  inward_name: `${outward} (in)`,
  symmetric: false,
  blocks_target: false,
  link_count: 0,
  ...fields,
});
const link = (id: string, typeId: string): CardLink => ({ id, link_type_id: typeId, name: "x", direction: "outward", blocks_target: false, other: { hidden: true } });

test("links of a type local to the board become the global twin or go", () => {
  const types = [type("g1", null, "blocks"), type("l1", "b1", "blocks"), type("l2", "b1", "fixes"), type("l3", "b1", "blocks", { blocks_target: true })];
  const links = [link("a", "g1"), link("b", "l1"), link("c", "l2"), link("d", "l3")];
  const { converted, dropped } = linkChangesOfMove(links, types);
  assert.deepEqual(converted.map((l) => l.id), ["b"]);
  assert.deepEqual(dropped.map((l) => l.id), ["c", "d"]);
});
