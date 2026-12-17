import assert from "node:assert/strict";
import { test } from "node:test";
import { filterQuery, filtersOf, hasActiveFilters, toggleLabel } from "./cardsFilters.ts";

test("without parameters done cards are hidden and nothing else is filtered", () => {
  const filters = filtersOf(new URLSearchParams(""));
  assert.deepEqual(filters, { title: "", labels: [], isShowingDone: false });
  assert.equal(filterQuery(filters), "done=hide");
  assert.equal(hasActiveFilters(filters), true);
});

test("done=show with nothing else is no filter at all", () => {
  const filters = filtersOf(new URLSearchParams("done=show"));
  assert.equal(hasActiveFilters(filters), false);
  assert.equal(filterQuery(filters), "");
});

test("label names repeat the parameter, so commas and ampersands survive", () => {
  const filters = filtersOf(new URLSearchParams("done=show&q=login&labels=Bug%2C+big&labels=R%26D&labels="));
  assert.deepEqual(filters.labels, ["Bug, big", "R&D"]);
  assert.deepEqual(new URLSearchParams(filterQuery(filters)).getAll("labels"), ["Bug, big", "R&D"]);
  assert.equal(new URLSearchParams(filterQuery(filters)).get("q"), "login");
});

test("toggling a label ignores case", () => {
  assert.deepEqual(toggleLabel([], "Bug"), ["Bug"]);
  assert.deepEqual(toggleLabel(["Bug", "Urgent"], "bug"), ["Urgent"]);
});
