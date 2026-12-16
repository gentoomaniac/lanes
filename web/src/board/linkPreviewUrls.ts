/** How many addresses of a card get a preview (the server's maxCardPreviews). */
export const MAX_CARD_PREVIEWS = 3;

// The server's linkPattern: an address ends at whitespace, quotes, angle or square brackets and
// parentheses, which keeps the bracket of a Markdown link out.
const LINK_PATTERN = /https?:\/\/[^\s<>"'`[\]()]+/g;
const MAX_CANDIDATES_IN_DESCRIPTION = 50;

/** The address as the server's cache key spells it (pkg/linkpreview Normalize), or null when it is no http(s) address. */
export function normalizeLinkUrl(raw: string): string | null {
  let url: URL;
  try {
    url = new URL(raw.trim());
  } catch {
    return null;
  }
  if ((url.protocol !== "http:" && url.protocol !== "https:") || url.username || url.password) return null;
  url.hash = "";
  return url.href;
}

/**
 * The addresses a card gets previews for, like the server works them out (extractLinkURLs): the
 * title when it is one address, then those in the description, without the dismissed ones and
 * at most MAX_CARD_PREVIEWS. Both sides can differ on odd spellings of an address; the server's
 * answer after saving is the truth, this is only for the placeholders of the editor.
 */
export function extractLinkUrls(title: string, description: string, dismissed: readonly string[]): string[] {
  const trimmedTitle = title.trim();
  const candidates = /\s/.test(trimmedTitle) ? [] : [trimmedTitle];
  candidates.push(...(description.match(LINK_PATTERN) ?? []).slice(0, MAX_CANDIDATES_IN_DESCRIPTION));
  const urls: string[] = [];
  for (const candidate of candidates) {
    const address = normalizeLinkUrl(candidate.replace(/[.,;:!?*_]+$/, ""));
    if (address === null || urls.includes(address) || dismissed.includes(address)) continue;
    urls.push(address);
    if (urls.length === MAX_CARD_PREVIEWS) break;
  }
  return urls;
}
