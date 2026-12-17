import { useMemo } from "react";

/** The filters of the cards page that live in the URL. Done cards are hidden unless `done=show`. */
export interface CardsFilters {
  title: string;
  labels: string[];
  isShowingDone: boolean;
}

export function filtersOf(params: URLSearchParams): CardsFilters {
  return {
    title: params.get("q") ?? "",
    // Label names can hold commas, so each one is a `labels` parameter of its own.
    labels: params.getAll("labels").filter((name) => name !== ""),
    isShowingDone: params.get("done") === "show",
  };
}

/** The filters narrow the list, so an empty list may be their doing. */
export function hasActiveFilters(filters: CardsFilters): boolean {
  return filters.title !== "" || filters.labels.length > 0 || !filters.isShowingDone;
}

/** Whether `name` is chosen: label names match ignoring case, as the API does. */
export function isLabelChosen(labels: string[], name: string): boolean {
  return labels.some((chosen) => chosen.toLowerCase() === name.toLowerCase());
}

/** The chosen label names with `name` added or removed. */
export function toggleLabel(labels: string[], name: string): string[] {
  return isLabelChosen(labels, name) ? labels.filter((chosen) => chosen.toLowerCase() !== name.toLowerCase()) : [...labels, name];
}

/** The filter part of the query string of `GET /me/cards`; the page adds the scope and the date range. */
export function filterQuery(filters: CardsFilters): string {
  const query = new URLSearchParams();
  if (filters.title) query.set("q", filters.title);
  for (const name of filters.labels) query.append("labels", name);
  if (!filters.isShowingDone) query.set("done", "hide");
  return query.toString();
}

/** The filters of the URL and their request query, unchanged until the URL changes. */
export function useCardsFilters(params: URLSearchParams): { filters: CardsFilters; query: string } {
  const paramString = params.toString();
  return useMemo(() => {
    const filters = filtersOf(new URLSearchParams(paramString));
    return { filters, query: filterQuery(filters) };
  }, [paramString]);
}
