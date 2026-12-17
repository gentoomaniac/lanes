/**
 * A freshly fetched page of messages, where each message that `isChanged` (a per-message fetch
 * began after the page was requested) stays as the list has it now: that data is newer than
 * the page's snapshot. Messages the list lacks are taken from the page.
 */
export function keepChanged<T extends { id: string }>(page: T[], current: T[], isChanged: (id: string) => boolean): T[] {
  const currentById = new Map(current.map((item) => [item.id, item]));
  return page.map((item) => (isChanged(item.id) ? (currentById.get(item.id) ?? item) : item));
}
