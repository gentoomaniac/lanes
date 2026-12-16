import type { Reaction } from "../types.ts";

/** How many reactors the server names per reaction (`users`); `count` is the number of all. */
const MAX_NAMED = 10;

/** What the reactions of an item look like once `person` has added or taken back their reaction with `emoji`. */
export function withReaction(reactions: Reaction[], emoji: string, isAdding: boolean, person: { id: string; name: string }): Reaction[] {
  if (isAdding) {
    const group = reactions.find((existing) => existing.emoji === emoji);
    if (!group) return [...reactions, { emoji, count: 1, mine: true, users: [person] }];
    if (group.mine) return reactions;
    const joined: Reaction = { ...group, count: group.count + 1, mine: true, users: group.users.length < MAX_NAMED ? [...group.users, person] : group.users };
    return reactions.map((existing) => (existing === group ? joined : existing));
  }
  return reactions.flatMap((existing) => {
    if (existing.emoji !== emoji || !existing.mine) return [existing];
    if (existing.count <= 1) return [];
    return [{ ...existing, count: existing.count - 1, mine: false, users: existing.users.filter((who) => who.id !== person.id) }];
  });
}
