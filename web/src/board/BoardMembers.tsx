import { AvatarStack } from "../components/Avatar";
import { MemberIdentity } from "../components/MemberIdentity";
import { Popover } from "../components/Popover";
import { useBoard } from "./BoardContext";

const MAX_SHOWN_AVATARS = 4;

/** The header's member avatars; they open the member list. Only editors manage members, in the board settings. */
export function BoardMembers({ onManage }: { onManage: () => void }) {
  const { view, canEdit } = useBoard();
  return (
    <Popover
      button={<AvatarStack people={view.members} max={MAX_SHOWN_AVATARS} />}
      buttonClassName="board-members-button"
      buttonTitle={`${view.members.length} members`}
      buttonLabel={`${view.members.length} members, show list`}
      title="Board members"
      align="right"
    >
      {(close) => (
        <div className="members-popover">
          <ul className="member-list">
            {view.members.map((member) => (
              <li key={member.user_id} className="member-row">
                <MemberIdentity person={member} avatarSize="sm" nameClassName="member-name" />
                <span className="role-badge">{member.role}</span>
              </li>
            ))}
          </ul>
          {canEdit && (
            <button
              className="button"
              onClick={() => {
                close();
                onManage();
              }}
            >
              Manage members
            </button>
          )}
        </div>
      )}
    </Popover>
  );
}
