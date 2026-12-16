import { useState } from "react";

function initials(name: string): string {
  const words = name.trim().split(/\s+/).filter(Boolean);
  if (words.length === 0) return "?";
  const letters = words.length === 1 ? words[0].slice(0, 2) : words[0][0] + words[words.length - 1][0];
  return letters.toUpperCase();
}

/** What the server adds to a user summary when the user is a bot (`bot` in docs/design.md). */
export interface BotInfo {
  kind: "person" | "team";
  /** The person of a personal bot; null for a visitor and once the bot has no owner. */
  owner: { id: string; name: string; avatar_color: string; avatar_url: string | null } | null;
  /** The team of a team bot, for the team's members only. */
  team_name: string | null;
}

/** The name with whose bot it is, as shown to the pointer and read by screen readers. */
export function botLabel(name: string, bot?: BotInfo | null): string {
  if (!bot) return name;
  if (bot.owner) return `${name} (bot of ${bot.owner.name})`;
  if (bot.kind === "team") return bot.team_name ? `${name} (bot of team ${bot.team_name})` : `${name} (team bot)`;
  return `${name} (bot)`;
}

type AvatarSize = "sm" | "md" | "lg";

interface AvatarProps {
  name: string;
  color: string;
  /** The uploaded picture; the initials on `color` show without one and when it fails to load. */
  url?: string | null;
  size?: AvatarSize;
  /** Shown as tooltip; defaults to the name. */
  title?: string;
  /** Given for a bot: it shows as its owner, with the bot's own icon (`url`) as a badge. */
  bot?: BotInfo | null;
}

/** A picture in a circle that gives way to `fallback` when there is none or it fails to load. */
function Picture({ url, alt, fallback }: { url?: string | null; alt: string; fallback: React.ReactNode }) {
  const [failedUrl, setFailedUrl] = useState<string | null>(null);
  if (!url || url === failedUrl) return fallback;
  return <img src={url} alt={alt} loading="lazy" onError={() => setFailedUrl(url)} />;
}

function RobotGlyph() {
  return (
    <svg className="avatar-robot" viewBox="0 0 24 24" aria-hidden="true" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
      <rect x="4" y="8" width="16" height="11" rx="3" />
      <path d="M12 4v4M9 13v1M15 13v1" />
    </svg>
  );
}

export function Avatar({ name, color, url, size = "md", title, bot }: AvatarProps) {
  if (bot) return <BotAvatar name={name} color={color} url={url} size={size} title={title ?? botLabel(name, bot)} bot={bot} />;
  return (
    <span className={`avatar avatar-${size}`} style={{ background: color }} title={title ?? name}>
      <Picture url={url} alt={name} fallback={initials(name)} />
    </span>
  );
}

/** A bot's icon on its own: the uploaded picture, or a robot on the bot's colour. */
export function BotIcon({ color, url, size = "md" }: { color: string; url?: string | null; size?: AvatarSize }) {
  return (
    <span className={`avatar avatar-${size}`} style={{ background: color }}>
      <Picture url={url} alt="" fallback={<RobotGlyph />} />
    </span>
  );
}

/**
 * A bot as GitHub shows an app acting for a person: the owner's avatar with the bot's icon as a
 * small badge at the bottom right. Without a visible owner the bot's icon is the avatar and the
 * badge a plain robot, so a bot never passes for a person.
 */
function BotAvatar({ name, color, url, size, title, bot }: { name: string; color: string; url?: string | null; size: AvatarSize; title: string; bot: BotInfo }) {
  const owner = bot.owner;
  return (
    <span className={`avatar-bot avatar-bot-${size}`} title={title} role="img" aria-label={title}>
      {owner ? (
        <span className={`avatar avatar-${size}`} style={{ background: owner.avatar_color }}>
          <Picture url={owner.avatar_url} alt="" fallback={initials(owner.name)} />
        </span>
      ) : (
        <BotIcon color={color} url={url} size={size} />
      )}
      <span className="avatar-bot-badge" style={{ background: color }}>
        {owner ? <Picture url={url} alt={name} fallback={<RobotGlyph />} /> : <RobotGlyph />}
      </span>
    </span>
  );
}

type Person = { name: string; avatar_color: string; avatar_url?: string | null; bot?: BotInfo | null };

/** Overlapping avatars, with a "+n" circle once there are more than `max`. */
export function AvatarStack({ people, max = 4, size }: { people: Person[]; max?: number; size?: AvatarSize }) {
  const shown = people.slice(0, max);
  return (
    <span className="avatar-stack">
      {shown.map((person, i) => (
        <Avatar key={i} name={person.name} color={person.avatar_color} url={person.avatar_url} size={size} bot={person.bot} />
      ))}
      {people.length > max && (
        <span className={`avatar avatar-${size ?? "md"} avatar-more`} title={people.slice(max).map((person) => botLabel(person.name, person.bot)).join(", ")}>
          +{people.length - max}
        </span>
      )}
    </span>
  );
}
