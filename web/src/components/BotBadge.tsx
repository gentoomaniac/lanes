export type BotOwnerKind = "you" | "person" | "your_team" | "team";

interface BotBadgeProps {
  /** Whose bot it is as far as the viewer may know: a person's name and email, one of the viewer's teams, or "a team". */
  owner?: string;
  kind?: BotOwnerKind;
}

const KIND_LABELS: Record<BotOwnerKind, string> = {
  you: "Your bot",
  your_team: "Your team's bot",
  person: "Person's bot",
  team: "Team bot",
};

/**
 * Marks a bot account and says whose it is. Anyone can name a bot, a person or a team anything, so
 * the kind comes from the server as a fixed chip that no name can imitate, and the owner's name
 * follows as plain text of its own, never as a part of the chip.
 */
export function BotBadge({ owner, kind }: BotBadgeProps) {
  return (
    <>
      <span className="role-badge">{kind ? KIND_LABELS[kind] : "Bot"}</span>
      {owner && kind !== "you" && <span className="hint bot-owner">{owner}</span>}
    </>
  );
}
