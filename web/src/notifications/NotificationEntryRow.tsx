import { formatAgo } from "../chat/time";
import { Avatar, botLabel } from "../components/Avatar";
import { AutomationAvatar } from "../components/AutomationAvatar";
import { Icon } from "../components/Icon";
import { describe } from "./describe";
import type { NotificationEntry } from "./types";

/** One entry of the bell's panel or of the notifications page: who did what, where, and when. */
export function NotificationEntryRow({ entry, onOpen, onMarkRead }: { entry: NotificationEntry; onOpen: () => void; onMarkRead: () => void }) {
  const { action, subject, suffix } = describe(entry);
  const isAutomation = !entry.actor && typeof entry.data.automation_list_id === "string";
  return (
    <li className={`notification-entry ${entry.is_read ? "" : "unread"}`}>
      <button className="notification-main" onClick={onOpen}>
        {entry.actor ? (
          <Avatar name={entry.actor.name} color={entry.actor.avatar_color} url={entry.actor.avatar_url} bot={entry.actor.bot} />
        ) : isAutomation ? (
          <AutomationAvatar title="Automation" />
        ) : (
          <span className="avatar avatar-md notification-system">
            <Icon name="clock" size={16} />
          </span>
        )}
        <span className="notification-text">
          <span>
            {entry.actor && <strong>{botLabel(entry.actor.name, entry.actor.bot)} </strong>}
            {isAutomation && <strong>Automation </strong>}
            {action && `${action} `}
            <strong>{subject}</strong>
            {suffix && ` ${suffix}`}
          </span>
          <span className="hint">{[entry.card && entry.board?.title, formatAgo(entry.created_at)].filter(Boolean).join(" · ")}</span>
        </span>
      </button>
      {!entry.is_read && (
        <button className="icon-button" aria-label="Mark as read" title="Mark as read" onClick={onMarkRead}>
          <Icon name="check" size={16} />
        </button>
      )}
    </li>
  );
}
