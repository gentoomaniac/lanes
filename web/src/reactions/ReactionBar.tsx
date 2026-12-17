import { useEffect, useRef, useState } from "react";
import { api, errorMessage } from "../api";
import { Icon } from "../components/Icon";
import { Popover } from "../components/Popover";
import { useSession } from "../session";
import type { Reaction } from "../types";
import { EmojiPicker } from "./EmojiPicker";
import { withReaction } from "./optimistic";
import "./reactions.css";

/** How long a finger rests on a chip to see who reacted (a touch screen has no hover). */
const LONG_PRESS_MS = 500;
/** How long the names of a long press stay. */
const PEEK_MS = 4000;
/** How many different emoji an item holds; the server refuses a 21st. */
const MAX_EMOJI = 20;

interface ReactionBarProps {
  /** The item's API path without the trailing "/reactions", for example `/cards/<id>`. */
  path: string;
  reactions: Reaction[];
  /** Whether the user may react; others see the chips but cannot click them. */
  canReact: boolean;
  /** Called with the reactions to show: at once with the expected ones, then with the server's. */
  onChange: (reactions: Reaction[]) => void;
  /**
   * The `mark` of the guard of whatever refetches the item on events (see newestRequest.ts). The
   * server's answer to a change is dropped when such a refetch began after the change was sent:
   * the refetch is newer than the answer's snapshot, which may predate another user's change.
   */
  markRequest?: () => () => boolean;
  /** The small form on a board's card: the reactors are not named, the add button shows on hover, and a failure goes to onError instead of under the chips. */
  isOnCardFront?: boolean;
  onError?: (message: string) => void;
}

const ALWAYS_CURRENT = () => () => true;

/** The server names the first few reactors only; the others are counted. */
function whoReacted(reaction: Reaction) {
  if (reaction.users.length === 0) return `${reaction.count} ${reaction.count === 1 ? "person" : "people"} reacted with ${reaction.emoji}`;
  const others = reaction.count - reaction.users.length;
  const names = reaction.users.map((user) => user.name).join(", ");
  return `${others > 0 ? `${names} and ${others} ${others === 1 ? "other" : "others"}` : names} reacted with ${reaction.emoji}`;
}

/** What a screen reader says for a chip on a board's card, which has no names to read. */
function chipLabel(reaction: Reaction, canReact: boolean) {
  const people = `${reaction.count} ${reaction.count === 1 ? "person" : "people"}${reaction.mine ? ", including you" : ""}`;
  return canReact ? `React with ${reaction.emoji}, ${people}` : `${reaction.emoji}, ${people}`;
}

/** The chips under a card, comment or message ("👍 3"), and the button that adds a reaction. */
export function ReactionBar({ path, reactions, canReact, onChange, markRequest = ALWAYS_CURRENT, isOnCardFront = false, onError }: ReactionBarProps) {
  const { user } = useSession();
  const [error, setError] = useState("");
  const [peeked, setPeeked] = useState<Reaction | null>(null);
  const pressTimer = useRef<number>();
  // Set by a long press, so that the click that ends it does not also toggle the reaction.
  const wasLongPress = useRef(false);

  useEffect(() => () => window.clearTimeout(pressTimer.current), []);
  useEffect(() => {
    if (!peeked) return;
    const timer = window.setTimeout(() => setPeeked(null), PEEK_MS);
    return () => window.clearTimeout(timer);
  }, [peeked]);

  const react = async (emoji: string, isAdding: boolean) => {
    if (!user || !canReact) return;
    setError("");
    const before = reactions;
    const isCurrent = markRequest();
    onChange(withReaction(reactions, emoji, isAdding, { id: user.id, name: user.name }));
    try {
      const url = `${path}/reactions/${encodeURIComponent(emoji)}`;
      const answer = await (isAdding ? api.put<Reaction[]>(url) : api.delete<Reaction[]>(url));
      if (isCurrent()) onChange(answer);
    } catch (problem) {
      if (isCurrent()) onChange(before);
      if (onError) onError(errorMessage(problem));
      else setError(errorMessage(problem));
    }
  };

  if (reactions.length === 0 && !canReact) return null;
  return (
    <div className={`reaction-bar ${reactions.length === 0 ? "is-empty" : ""} ${isOnCardFront ? "on-card-front" : ""}`}>
      {reactions.map((reaction) => (
        <button
          key={reaction.emoji}
          type="button"
          className={`reaction-chip ${reaction.mine ? "mine" : ""}`}
          aria-pressed={reaction.mine}
          aria-disabled={!canReact}
          aria-label={isOnCardFront ? chipLabel(reaction, canReact) : `${reaction.count} × ${reaction.emoji}`}
          title={whoReacted(reaction)}
          onPointerDown={(event) => {
            if (event.pointerType !== "touch") return;
            wasLongPress.current = false;
            pressTimer.current = window.setTimeout(() => {
              wasLongPress.current = true;
              setPeeked(reaction);
            }, LONG_PRESS_MS);
          }}
          onPointerUp={() => window.clearTimeout(pressTimer.current)}
          onPointerCancel={() => window.clearTimeout(pressTimer.current)}
          onContextMenu={(event) => wasLongPress.current && event.preventDefault()}
          onClick={() => {
            if (wasLongPress.current) {
              wasLongPress.current = false;
              return;
            }
            void react(reaction.emoji, !reaction.mine);
          }}
        >
          <span aria-hidden="true">{reaction.emoji}</span> <span className="reaction-count">{reaction.count}</span>
        </button>
      ))}
      {canReact && reactions.length < MAX_EMOJI && (
        <Popover button={<Icon name="smile" size={16} />} buttonClassName="reaction-add" buttonTitle="Add reaction" buttonLabel="Add reaction" title="Add reaction">
          {(close) => (
            <EmojiPicker
              onPick={(emoji) => {
                close();
                void react(emoji, true);
              }}
            />
          )}
        </Popover>
      )}
      {peeked && (
        <p className="reaction-peek" role="status">
          {whoReacted(peeked)}
        </p>
      )}
      {error && <p className="form-error reaction-error">{error}</p>}
    </div>
  );
}
