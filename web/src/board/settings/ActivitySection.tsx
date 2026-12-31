import { useNavigate } from "react-router";
import { OWNER_ONLY_NOTE } from "../../components/visibility";
import { boardPath } from "../paths";
import type { ActivityVisibility } from "../../types";
import { useAttempt, useBoard } from "../BoardContext";
import { useBoardPanels } from "../BoardPanels";

const ACTIVITY_VISIBILITY_SWITCHES: { key: keyof ActivityVisibility; label: string }[] = [
  { key: "editors", label: "Editors" },
  { key: "viewers", label: "Viewers" },
  { key: "readers", label: "Everybody else who can read the board (instance and public boards)" },
];

/** Who sees the board's activity, and the way into the activity panel. */
export function ActivitySection() {
  const { view, isOwner, patchBoard } = useBoard();
  const { setActivityOpen } = useBoardPanels();
  const attempt = useAttempt();
  const navigate = useNavigate();

  const changeActivityVisibility = (change: Partial<ActivityVisibility>) => attempt(() => patchBoard({ activity_visibility: change }));

  return (
    <>
      <p className="hint">Who sees the changes made on this board (moves, new cards, members, due dates…), in the activity panel and on each card. The owner always does. Comments are not affected. The board log, on the next page, follows the same switches, except that readers who are not members never see it.</p>
      {ACTIVITY_VISIBILITY_SWITCHES.map(({ key, label }) => (
        <label key={key} className="switch-row">
          <input
            type="checkbox"
            checked={view.board.activity_visibility[key]}
            disabled={!isOwner}
            aria-describedby={isOwner ? undefined : "owner-only-activity-note"}
            onChange={(e) => void changeActivityVisibility({ [key]: e.target.checked })}
          />
          {label}
        </label>
      ))}
      {!isOwner && (
        <p id="owner-only-activity-note" className="hint">
          {OWNER_ONLY_NOTE}
        </p>
      )}
      {view.can_see_activity && (
        <div className="row">
          <button
            className="button"
            onClick={() => {
              setActivityOpen(true);
              navigate(boardPath(view.board, view.my_role));
            }}
          >
            Open activity
          </button>
        </div>
      )}
    </>
  );
}
