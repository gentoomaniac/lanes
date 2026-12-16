import { forwardRef, useImperativeHandle, useMemo } from "react";
import { Avatar, botLabel } from "../components/Avatar";
import type { CardPickerHandle } from "../components/CardPicker";
import { useListSelection } from "../components/useListSelection";
import type { ChatMember } from "./types";

const MAX_SHOWN = 8;

interface MemberPickerProps {
  members: ChatMember[];
  /** What the user typed after the @. */
  query: string;
  onPick: (member: ChatMember) => void;
}

/** The people of the channel whose name contains the query; keys are handled like in CardPicker. */
export const MemberPicker = forwardRef<CardPickerHandle, MemberPickerProps>(function MemberPicker({ members, query, onPick }, ref) {
  const matches = useMemo(() => {
    const needle = query.toLowerCase();
    return members.filter((member) => member.name.toLowerCase().includes(needle)).slice(0, MAX_SHOWN);
  }, [members, query]);
  const { activeIndex, handleKeyDown } = useListSelection(matches, onPick);
  useImperativeHandle(ref, () => ({ handleKeyDown }));

  if (matches.length === 0) return null;
  return (
    <ul className="card-picker">
      {matches.map((member, index) => (
        <li key={member.id}>
          <button
            type="button"
            className={`card-picker-result member-picker-result ${index === activeIndex ? "active" : ""}`}
            onMouseDown={(event) => {
              event.preventDefault();
              onPick(member);
            }}
          >
            <Avatar name={member.name} color={member.avatar_color} url={member.avatar_url} size="sm" bot={member.bot} />
            <span className="card-picker-title">{botLabel(member.name, member.bot)}</span>
          </button>
        </li>
      ))}
    </ul>
  );
});
