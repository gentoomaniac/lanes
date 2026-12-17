import type { CardSummary, Label, Person } from "../types";

// The board filter is kept in the URL query string (?q=…&labels=…&members=…&due=…), so that it
// survives a reload and can be shared. It runs in the browser over the loaded board.

export type DueFilter = "overdue" | "day" | "week" | "none" | "done";

export const DUE_FILTER_LABELS: Record<DueFilter, string> = {
  overdue: "Overdue",
  day: "Due in the next day",
  week: "Due in the next week",
  none: "No due date",
  done: "Marked complete",
};

export type LinkFilter = "blocked" | "blocking";

export const LINK_FILTER_LABELS: Record<LinkFilter, string> = {
  blocked: "Blocked by another card",
  blocking: "Blocking another card",
};

/** In `labels` and `members`: cards without any label or member. */
export const NONE = "none";
/** In `members`: whoever opens the link, so a shared "my cards" filter works for everybody. */
export const ME = "me";

export interface CardFilter {
  keyword: string;
  /** Label ids or NONE; a card matches when it has any of them. */
  labels: string[];
  /** User ids, ME or NONE; a card matches when it has any of them. */
  members: string[];
  due: DueFilter | null;
  /** A card matches when it is any of them. */
  links: LinkFilter[];
}

export const EMPTY_FILTER: CardFilter = { keyword: "", labels: [], members: [], due: null, links: [] };

const DAY_MS = 24 * 60 * 60 * 1000;
const WEEK_MS = 7 * DAY_MS;

function splitList(value: string | null): string[] {
  return value ? value.split(",") : [];
}

export function parseFilter(params: URLSearchParams): CardFilter {
  const due = params.get("due");
  return {
    keyword: params.get("q") ?? "",
    labels: splitList(params.get("labels")),
    members: splitList(params.get("members")),
    due: due && due in DUE_FILTER_LABELS ? (due as DueFilter) : null,
    links: splitList(params.get("links")).filter((link): link is LinkFilter => link in LINK_FILTER_LABELS),
  };
}

export function filterToParams(filter: CardFilter): URLSearchParams {
  const params = new URLSearchParams();
  if (filter.keyword) params.set("q", filter.keyword);
  if (filter.labels.length) params.set("labels", filter.labels.join(","));
  if (filter.members.length) params.set("members", filter.members.join(","));
  if (filter.due) params.set("due", filter.due);
  if (filter.links.length) params.set("links", filter.links.join(","));
  return params;
}

export function isFilterActive(filter: CardFilter): boolean {
  return filter.keyword.trim() !== "" || filter.labels.length > 0 || filter.members.length > 0 || filter.due !== null || filter.links.length > 0;
}

interface FilterContext {
  labels: Label[];
  members: Person[];
  myUserId: string | undefined;
  now: number;
}

function matchesDue(card: CardSummary, due: DueFilter, now: number): boolean {
  if (due === "none") return card.due_at === null;
  if (due === "done") return card.due_at !== null && card.due_complete;
  if (card.due_at === null || card.due_complete) return false;
  const remainingMs = new Date(card.due_at).getTime() - now;
  if (due === "overdue") return remainingMs < 0;
  return remainingMs >= 0 && remainingMs <= (due === "day" ? DAY_MS : WEEK_MS);
}

/** Within one group any choice matches; all groups have to match. */
export function matchesFilter(card: CardSummary, filter: CardFilter, { labels, members, myUserId, now }: FilterContext): boolean {
  const cardLabels = labels.filter((label) => card.label_ids.includes(label.id));
  const cardMembers = members.filter((member) => card.member_ids.includes(member.user_id));

  const keyword = filter.keyword.trim().toLowerCase();
  if (keyword) {
    const haystack = [card.title, ...cardLabels.map((label) => label.name), ...cardMembers.map((member) => member.name)];
    // The number of the card (42, #42) or its reference (LT-42) finds it, besides the words; a
    // copy saved for offline reading before cards had them has neither.
    const isReference = [String(card.number), (card.ref ?? "").toLowerCase()].includes(keyword.replace(/^#/, ""));
    if (!isReference && !haystack.some((text) => text.toLowerCase().includes(keyword))) return false;
  }
  if (filter.labels.length) {
    const hasWanted = filter.labels.some((wanted) => (wanted === NONE ? card.label_ids.length === 0 : card.label_ids.includes(wanted)));
    if (!hasWanted) return false;
  }
  if (filter.members.length) {
    const hasWanted = filter.members.some((wanted) => {
      if (wanted === NONE) return card.member_ids.length === 0;
      return card.member_ids.includes(wanted === ME ? (myUserId ?? "") : wanted);
    });
    if (!hasWanted) return false;
  }
  if (filter.links.length && !filter.links.some((wanted) => card[wanted])) return false;
  return filter.due === null || matchesDue(card, filter.due, now);
}

/** Adds the value to the list, or removes it when it is already there. */
export function toggled(values: string[], value: string): string[] {
  return values.includes(value) ? values.filter((existing) => existing !== value) : [...values, value];
}
