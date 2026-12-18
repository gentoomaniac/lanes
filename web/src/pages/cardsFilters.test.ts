import assert from "node:assert/strict";
import { test } from "node:test";
import { activeFilterCount, cardsQuery, filtersOf, sortOf, toggleLabel } from "./cardsFilters.ts";

test("without parameters done cards are hidden and nothing counts as a filter", () => {
  const filters = filtersOf(new URLSearchParams(""));
  assert.deepEqual(filters, { scope: "all", isAssignedOnly: false, title: "", labels: [], isShowingDone: false });
  assert.equal(cardsQuery(filters, "due"), "done=hide");
  assert.equal(activeFilterCount(filters), 0);
});

test("every deviation from the defaults counts, each chosen label on its own", () => {
  const filters = filtersOf(new URLSearchParams("done=show&q=login&scope=personal&assigned=true&labels=Bug&labels=Urgent"));
  assert.equal(activeFilterCount(filters), 6);
  assert.equal(activeFilterCount(filtersOf(new URLSearchParams("done=show"))), 1);
});

test("label names repeat the parameter, so commas and ampersands survive", () => {
  const filters = filtersOf(new URLSearchParams("done=show&q=login&labels=Bug%2C+big&labels=R%26D&labels="));
  assert.deepEqual(filters.labels, ["Bug, big", "R&D"]);
  const query = new URLSearchParams(cardsQuery(filters, "due"));
  assert.deepEqual(query.getAll("labels"), ["Bug, big", "R&D"]);
  assert.equal(query.get("q"), "login");
  assert.equal(query.get("done"), null);
});

test("the request carries scope, assignment and a sort other than the default", () => {
  const filters = filtersOf(new URLSearchParams("scope=team%3Aabc&assigned=true"));
  assert.equal(cardsQuery(filters, "title"), "scope=team%3Aabc&assigned=true&done=hide&sort=title");
});

test("an unknown sort falls back to the due date", () => {
  assert.equal(sortOf(new URLSearchParams("sort=title")), "title");
  assert.equal(sortOf(new URLSearchParams("sort=nonsense")), "due");
});

test("toggling a label ignores case", () => {
  assert.deepEqual(toggleLabel([], "Bug"), ["Bug"]);
  assert.deepEqual(toggleLabel(["Bug", "Urgent"], "bug"), ["Urgent"]);
});
