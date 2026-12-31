import { Avatar, botLabel } from "../components/Avatar";
import { AutomationAvatar } from "../components/AutomationAvatar";
import type { BoardActivityItem } from "../types";
import { useOpenCard } from "./archive";
import { useBoard } from "./BoardContext";
import { automationActorLabel, automationAuthorsMeta } from "./card/describeChange";
import { formatDateTime } from "./dates";

/** One recorded change of the board, as the activity panel and the board log list it: who, what (`text`), the card and when. */
export function ActivityRow({ item, text }: { item: BoardActivityItem; text: string }) {
  const { view } = useBoard();
  const openCard = useOpenCard();
  const automation = automationActorLabel(item, view);
  const author = automation ?? item.user_name ?? "Someone";
  return (
    <li className="archive-item">
      {automation ? <AutomationAvatar size="sm" title={automation} /> : <Avatar name={author} color={item.avatar_color ?? ""} url={item.avatar_url} size="sm" bot={item.bot} />}
      <div className="archive-item-main">
        <strong>{botLabel(author, item.bot)}</strong> {text}
        {item.card_id && item.card_title && (
          <button className="archive-item-title" onClick={() => openCard(item.card_id!)}>
            {item.card_title}
          </button>
        )}
        <p className="archive-item-meta">{[formatDateTime(item.created_at), automationAuthorsMeta(item)].filter(Boolean).join(" · ")}</p>
      </div>
    </li>
  );
}
