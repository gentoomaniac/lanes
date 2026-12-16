import { useNavigate } from "react-router";
import { boardPath } from "../../pages/settings/sections";
import { useAttempt, useBoard } from "../BoardContext";
import { useBoardPanels } from "../BoardPanels";

/** The archive lane switch and the way into the archive panel. */
export function ArchiveSection() {
  const { view, canEdit, patchBoard } = useBoard();
  const { setArchiveOrigin } = useBoardPanels();
  const attempt = useAttempt();
  const navigate = useNavigate();

  const changeArchiveLane = (showArchiveLane: boolean) => attempt(() => patchBoard({ show_archive_lane: showArchiveLane }));

  return (
    <>
      <label className="switch-row">
        <input type="checkbox" checked={view.board.show_archive_lane} disabled={!canEdit} onChange={(e) => void changeArchiveLane(e.target.checked)} />
        Show archive lane
      </label>
      <p className="hint">Adds a read-only last lane with the archived cards and lists, for everybody on the board.</p>
      <div className="row">
        <button
          className="button"
          onClick={() => {
            setArchiveOrigin("settings");
            navigate(boardPath(view.board.id));
          }}
        >
          Open archive
        </button>
      </div>
    </>
  );
}
