import type { Visibility } from "../types";

export const VISIBILITIES: Visibility[] = ["members", "instance", "world"];

/** The wording of the choices, in the create and import dialogs and the board settings. */
export const VISIBILITY_LABELS: Record<Visibility, string> = {
  members: "People and teams: only the members of the board",
  instance: "Public: everybody with an account on this site can read",
  world: "Anyone with the link can read, without an account",
};

export const VISIBILITY_NAMES: Record<Visibility, string> = { members: "Members", instance: "Public", world: "Anyone with the link" };

export const VISIBILITY_ICONS: Record<Visibility, "lock" | "team" | "globe"> = { members: "lock", instance: "team", world: "globe" };

/** Shown where somebody sees an owner-only setting but may not change it. */
export const OWNER_ONLY_NOTE = "Only the board owner can change this";
