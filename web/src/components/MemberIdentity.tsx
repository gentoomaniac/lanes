import type { ReactNode } from "react";
import type { Person } from "../types";
import { Avatar } from "./Avatar";
import { BotBadge } from "./BotBadge";

interface MemberIdentityProps {
  person: Pick<Person, "name" | "email" | "avatar_color" | "avatar_url" | "is_bot" | "bot" | "bot_owner" | "bot_owner_kind">;
  avatarSize?: "sm" | "md" | "lg";
  isSelf?: boolean;
  /** Shows the email of a person (a bot has its owner shown instead). */
  showEmail?: boolean;
  /** Where the name goes; the member lists give it room, the pickers do not. */
  nameClassName?: string;
  /** Row-specific notes after the name, e.g. where the membership comes from. */
  children?: ReactNode;
}

/**
 * Avatar and name of someone in a member row or picker. Names are user-controlled, so a bot is
 * always marked with its badge here; rows only add what is theirs (roles, notes, actions).
 */
export function MemberIdentity({ person, avatarSize, isSelf, showEmail, nameClassName, children }: MemberIdentityProps) {
  return (
    <>
      <Avatar name={person.name} color={person.avatar_color} url={person.avatar_url} size={avatarSize} bot={person.bot} />
      <span className={nameClassName}>
        {person.name}
        {isSelf && " (you)"}
        {person.is_bot ? <BotBadge owner={person.bot_owner} kind={person.bot_owner_kind} /> : showEmail && <span className="hint"> {person.email}</span>}
        {children}
      </span>
    </>
  );
}
