import type { CardLink, Label, LinkType } from "../../types";

// What the server does with the labels and links of a card that moves to another board, so that
// the dialog can say it before the move (see "Moving cards between boards" in docs/design.md).
// matchLabels is pkg/api/card_move_labels.go in TypeScript; both are tested against
// pkg/api/testdata/label_matching.json, so the preview cannot drift from the server.

export interface DroppedLabel {
  name: string;
  color: string;
  reason: "no match" | "over the label limit";
}

export interface LabelMapping {
  /** The labels of the target board the card gets, in the order of the source labels. */
  keep: string[];
  /** Their names (the colour for a label with no name). */
  carried: string[];
  dropped: DroppedLabel[];
}

/** What two labels must share to stand for each other: the name, or for no name the colour; the two never match each other. */
function labelKey(label: Label): string {
  const name = label.name.trim().toLowerCase();
  return name ? `name:${name}` : `colour:${label.color}`;
}

/**
 * The target labels that stand for the card's labels, which come in the order of colour and id. The
 * target label is the one with the same key, the same colour first, then the smallest id. Two
 * source labels may share a target label, which the card has once. At most `limit` are kept.
 */
export function matchLabels(source: Label[], target: Label[], limit: number): LabelMapping {
  const mapping: LabelMapping = { keep: [], carried: [], dropped: [] };
  for (const label of source) {
    const candidates = target.filter((candidate) => labelKey(candidate) === labelKey(label));
    const sameColour = candidates.filter((candidate) => candidate.color === label.color);
    const pool = sameColour.length > 0 ? sameColour : candidates;
    const best = pool.reduce<Label | null>((smallest, candidate) => (smallest === null || candidate.id < smallest.id ? candidate : smallest), null);
    if (best === null) {
      mapping.dropped.push({ name: label.name, color: label.color, reason: "no match" });
    } else if (!mapping.keep.includes(best.id)) {
      if (mapping.keep.length >= limit) {
        mapping.dropped.push({ name: label.name, color: label.color, reason: "over the label limit" });
      } else {
        mapping.keep.push(best.id);
        mapping.carried.push(best.name.trim() ? best.name : best.color);
      }
    }
  }
  return mapping;
}

/**
 * The links of a type local to the board the card leaves: those with a global twin (the same names,
 * symmetry and blocking) become that type, the others are removed. `types` are the global types and
 * the types of the board the card leaves.
 */
export function linkChangesOfMove(links: CardLink[], types: LinkType[]): { converted: CardLink[]; dropped: CardLink[] } {
  const global = types.filter((type) => type.board_id === null);
  const converted: CardLink[] = [];
  const dropped: CardLink[] = [];
  for (const link of links) {
    const local = types.find((type) => type.id === link.link_type_id && type.board_id !== null);
    if (!local) continue;
    const hasTwin = global.some(
      (twin) => twin.outward_name === local.outward_name && twin.inward_name === local.inward_name && twin.symmetric === local.symmetric && twin.blocks_target === local.blocks_target,
    );
    (hasTwin ? converted : dropped).push(link);
  }
  return { converted, dropped };
}
