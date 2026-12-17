/** The longest card title the server takes, in characters (`checkTitle`). */
const MAX_TITLE_CHARS = 512;
/** How much of a text that is no address a title keeps when the whole text goes into the description. */
const SHORT_TITLE_CHARS = 80;

/** What the quick-add field sends for the text that was typed or pasted. */
export interface InboxCardText {
  title: string;
  description?: string;
}

/**
 * A pasted address is the title as it is. A text too long for a title goes into the description
 * whole, with a short title: the host of an address, else the beginning of the text.
 */
export function inboxCardText(text: string): InboxCardText {
  const trimmed = text.trim();
  const characters = [...trimmed];
  if (characters.length <= MAX_TITLE_CHARS) return { title: trimmed };
  return { title: hostOf(trimmed) ?? `${characters.slice(0, SHORT_TITLE_CHARS).join("").trimEnd()}…`, description: trimmed };
}

function hostOf(text: string): string | null {
  try {
    return new URL(text).host || null;
  } catch {
    return null;
  }
}

/** The first line of a description's beginning, for the list: Markdown as written, cut at the first line break. */
export function firstLine(excerpt: string): string {
  return excerpt.split("\n").find((line) => line.trim() !== "")?.trim() ?? "";
}
