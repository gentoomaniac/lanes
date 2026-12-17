const UUID = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

/** Whether the text is an id, in contrast to a board slug (LT) or a card number (42) in the same place of an address. */
export function isId(text: string): boolean {
  return UUID.test(text);
}
