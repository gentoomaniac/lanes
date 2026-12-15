import { useState } from "react";

function initials(name: string): string {
  const words = name.trim().split(/\s+/).filter(Boolean);
  if (words.length === 0) return "?";
  const letters = words.length === 1 ? words[0].slice(0, 2) : words[0][0] + words[words.length - 1][0];
  return letters.toUpperCase();
}

interface AvatarProps {
  name: string;
  color: string;
  /** The uploaded picture; the initials on `color` show without one and when it fails to load. */
  url?: string | null;
  size?: "sm" | "md" | "lg";
  /** Shown as tooltip; defaults to the name. */
  title?: string;
}

export function Avatar({ name, color, url, size = "md", title }: AvatarProps) {
  const [failedUrl, setFailedUrl] = useState<string | null>(null);
  const showPicture = url && url !== failedUrl;
  return (
    <span className={`avatar avatar-${size}`} style={{ background: color }} title={title ?? name}>
      {showPicture ? <img src={url} alt={name} loading="lazy" onError={() => setFailedUrl(url)} /> : initials(name)}
    </span>
  );
}

type Person = { name: string; avatar_color: string; avatar_url?: string | null };

/** Overlapping avatars, with a "+n" circle once there are more than `max`. */
export function AvatarStack({ people, max = 4, size }: { people: Person[]; max?: number; size?: AvatarProps["size"] }) {
  const shown = people.slice(0, max);
  return (
    <span className="avatar-stack">
      {shown.map((person, i) => (
        <Avatar key={i} name={person.name} color={person.avatar_color} url={person.avatar_url} size={size} />
      ))}
      {people.length > max && (
        <span className={`avatar avatar-${size ?? "md"} avatar-more`} title={people.slice(max).map((person) => person.name).join(", ")}>
          +{people.length - max}
        </span>
      )}
    </span>
  );
}
