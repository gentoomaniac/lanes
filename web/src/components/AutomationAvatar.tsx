import { Icon } from "./Icon";

/** The avatar of a change that nobody made: the automation of a team board's list. */
export function AutomationAvatar({ size = "md", title }: { size?: "sm" | "md"; title: string }) {
  return (
    <span className={`avatar avatar-${size} avatar-automation`} title={title}>
      <Icon name="bolt" size={size === "sm" ? 12 : 16} />
    </span>
  );
}
