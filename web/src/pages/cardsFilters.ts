import { useMemo } from "react";

export type CardsSort = "due" | "updated" | "title" | "board";

export const SORT_OPTIONS: { value: CardsSort; label: string }[] = [
  { value: "due", label: "Sort by due date" },
  { value: "updated", label: "Sort by recently changed" },
  { value: "title", label: "Sort by title" },
  { value: "board", label: "Sort by board" },
];

/** The filters of the cards page that live in the URL. Done cards are hidden unless `done=show`. */
export interface CardsFilters {
  /** `all`, `personal` or `team:<id>`. */
  scope: string;
  isAssignedOnly: boolean;
  title: string;
  labels: string[];
  isShowingDone: boolean;
}

export function filtersOf(params: URLSearchParams): CardsFilters {
  return {
    scope: params.get("scope") ?? "all",
    isAssignedOnly: params.get("assigned") === "true",
    title: params.get("q") ?? "",
    // Label names can hold commas, so each one is a `labels` parameter of its own.
    labels: params.getAll("labels").filter((name) => name !== ""),
    isShowingDone: params.get("done") === "show",
  };
}

export function sortOf(params: URLSearchParams): CardsSort {
  return SORT_OPTIONS.find((option) => option.value === params.get("sort"))?.value ?? "due";
}

/** How many filters differ from the page's defaults (all boards, done cards hidden); each chosen label counts. */
export function activeFilterCount(filters: CardsFilters): number {
  return (
    (filters.scope !== "all" ? 1 : 0) +
    (filters.isAssignedOnly ? 1 : 0) +
    (filters.title !== "" ? 1 : 0) +
    filters.labels.length +
    (filters.isShowingDone ? 1 : 0)
  );
}

/** Whether `name` is chosen: label names match ignoring case, as the API does. */
export function isLabelChosen(labels: string[], name: string): boolean {
  return labels.some((chosen) => chosen.toLowerCase() === name.toLowerCase());
}

/** The chosen label names with `name` added or removed. */
export function toggleLabel(labels: string[], name: string): string[] {
  return isLabelChosen(labels, name) ? labels.filter((chosen) => chosen.toLowerCase() !== name.toLowerCase()) : [...labels, name];
}

/** The query string of `GET /me/cards` for the filters and the sort; the page adds the date range. */
export function cardsQuery(filters: CardsFilters, sort: CardsSort): string {
  const query = new URLSearchParams();
  if (filters.scope !== "all") query.set("scope", filters.scope);
  if (filters.isAssignedOnly) query.set("assigned", "true");
  if (filters.title) query.set("q", filters.title);
  for (const name of filters.labels) query.append("labels", name);
  if (!filters.isShowingDone) query.set("done", "hide");
  if (sort !== "due") query.set("sort", sort);
  return query.toString();
}

/** The filters and sort of the URL and their request query, unchanged until the URL changes. */
export function useCardsFilters(params: URLSearchParams): { filters: CardsFilters; sort: CardsSort; query: string } {
  const paramString = params.toString();
  return useMemo(() => {
    const parsed = new URLSearchParams(paramString);
    const filters = filtersOf(parsed);
    const sort = sortOf(parsed);
    return { filters, sort, query: cardsQuery(filters, sort) };
  }, [paramString]);
}
