import type { ChatRefs } from "./types";

// Message bodies, card descriptions and comments hold references as #card:<id> and @user:<id>; the server resolves the ids
// per reader (see "Chat" in docs/design.md), so references, titles and names come from `refs`.
const REF_PATTERN = /(#card|@user):([0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})/g;

export type BodyPart = { text: string } | { kind: "card" | "user"; id: string; token: string };

export function cardToken(cardId: string): string {
  return `#card:${cardId}`;
}

export function userToken(userId: string): string {
  return `@user:${userId}`;
}

/** Cuts a body into plain text and references. */
export function splitBody(body: string): BodyPart[] {
  const parts: BodyPart[] = [];
  let last = 0;
  for (const match of body.matchAll(REF_PATTERN)) {
    if (match.index > last) parts.push({ text: body.slice(last, match.index) });
    parts.push({ kind: match[1] === "#card" ? "card" : "user", id: match[2], token: match[0] });
    last = match.index + match[0].length;
  }
  if (last < body.length) parts.push({ text: body.slice(last) });
  return parts;
}

/**
 * The chip for a reference: a span with the token in data-ref (the composer reads it back) and,
 * for a card the reader can open, its app path in data-href.
 */
export function buildChip(part: Extract<BodyPart, { kind: string }>, refs: ChatRefs, meId: string): HTMLSpanElement {
  const chip = document.createElement("span");
  chip.dataset.ref = part.token;
  if (part.kind === "card") {
    const card = refs.cards[part.id];
    chip.className = card ? "chat-chip chat-chip-card" : "chat-chip chat-chip-hidden";
    chip.textContent = card ? `#${card.ref}` : "#hidden card";
    if (card) chip.title = card.title;
    if (card) {
      chip.dataset.href = `/b/${card.board_id}/c/${part.id}`;
      chip.setAttribute("role", "link");
      chip.tabIndex = 0;
    }
  } else {
    const user = refs.users[part.id];
    chip.className = part.id === meId ? "chat-chip chat-chip-user chat-chip-me" : "chat-chip chat-chip-user";
    chip.textContent = `@${user ? user.name : "unknown user"}`;
  }
  return chip;
}
