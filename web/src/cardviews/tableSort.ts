import type { ViewCard } from "./viewCard";

export type SortKey = "number" | "title" | "board" | "list" | "labels" | "members" | "due" | "checklist" | "updated";
export type SortDirection = "asc" | "desc";

/** A value of the card to order by; null sorts last in either direction (no due date, no checklist). */
function sortValue(card: ViewCard, key: SortKey): string | number | null {
  switch (key) {
    case "number":
      return card.number;
    case "title":
      return card.title.toLowerCase();
    case "board":
      return card.boardTitle.toLowerCase();
    case "list":
      return card.listTitle.toLowerCase();
    case "labels":
      return card.labels.length;
    case "members":
      return card.members.length;
    case "due":
      return card.dueAt === null ? null : new Date(card.dueAt).getTime();
    case "checklist":
      return card.checklistTotal === 0 ? null : card.checklistDone / card.checklistTotal;
    case "updated":
      return card.updatedAt === null ? null : new Date(card.updatedAt).getTime();
  }
}

export function sortCards(cards: ViewCard[], key: SortKey, direction: SortDirection): ViewCard[] {
  const sign = direction === "asc" ? 1 : -1;
  // The values are worked out once per card, not on every comparison.
  const keyed = cards.map((card) => ({ card, value: sortValue(card, key) }));
  keyed.sort((a, b) => {
    if (a.value === b.value) return a.card.title.localeCompare(b.card.title);
    if (a.value === null) return 1;
    if (b.value === null) return -1;
    return (a.value < b.value ? -1 : 1) * sign;
  });
  return keyed.map(({ card }) => card);
}
