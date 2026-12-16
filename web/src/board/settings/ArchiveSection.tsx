import { useAttempt, useBoard } from "../BoardContext";
import { useBoardPanels } from "../BoardPanels";
import { SettingsSection } from "./SettingsSection";

/** The archive lane switch and the way into the archive panel. */
export function ArchiveSection({ onClose }: { onClose: () => void }) {
  const { view, canEdit, patchBoard } = useBoard();
  const { setArchiveOrigin } = useBoardPanels();
  const attempt = useAttempt();

  const changeArchiveLane = (showArchiveLane: boolean) => attempt(() => patchBoard({ show_archive_lane: showArchiveLane }));

  return (
    <SettingsSection title="Archive">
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
            onClose();
          }}
        >
          Open archive
        </button>
      </div>
    </SettingsSection>
  );
}
