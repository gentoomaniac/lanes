// The ids of the boards a user opened by their slug. A slug is looked up on the server, which a
// reload without a connection cannot do; the board itself may still be saved for offline reading,
// by its id. The lookup falls back to this list when the server cannot be reached. It is kept per
// user and holds boards the user has a role on only; the server decides access to the id anyway.

const KEY_PREFIX = "lanes-board-slugs:";

type SlugIds = Record<string, string>;

function read(userId: string): SlugIds {
  try {
    return JSON.parse(localStorage.getItem(KEY_PREFIX + userId) ?? "{}") as SlugIds;
  } catch {
    return {};
  }
}

export function rememberBoardSlug(userId: string, slug: string, boardId: string): void {
  // A renamed board has one slug again, not two.
  const others = Object.entries(read(userId)).filter(([, id]) => id !== boardId);
  try {
    localStorage.setItem(KEY_PREFIX + userId, JSON.stringify({ ...Object.fromEntries(others), [slug.toUpperCase()]: boardId }));
  } catch {
    // Without storage the offline reload of a slug address is not possible; nothing else suffers.
  }
}

export function rememberedBoardId(userId: string, slug: string): string | undefined {
  return read(userId)[slug.toUpperCase()];
}
