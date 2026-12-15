function initials(name: string): string {
  const words = name.trim().split(/\s+/).filter(Boolean);
  if (words.length === 0) return "?";
  const letters = words.length === 1 ? words[0].slice(0, 2) : words[0][0] + words[words.length - 1][0];
  return letters.toUpperCase();
}

interface AvatarProps {
  name: string;
  color: string;
  size?: "sm" | "md" | "lg";
  /** Shown as tooltip; defaults to the name. */
  title?: string;
}

export function Avatar({ name, color, size = "md", title }: AvatarProps) {
  return (
    <span className={`avatar avatar-${size}`} style={{ background: color }} title={title ?? name}>
      {initials(name)}
    </span>
  );
}

/** Avatars side by side, with a "+n" chip once there are more than `max`. */
export function AvatarStack({ people, max = 4, size }: { people: { name: string; avatar_color: string }[]; max?: number; size?: AvatarProps["size"] }) {
  const shown = people.slice(0, max);
  return (
    <span className="avatar-stack">
      {shown.map((person, i) => (
        <Avatar key={i} name={person.name} color={person.avatar_color} size={size} />
      ))}
      {people.length > max && <span className={`avatar avatar-${size ?? "md"} avatar-more`}>+{people.length - max}</span>}
    </span>
  );
}
