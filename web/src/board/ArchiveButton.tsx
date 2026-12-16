import { Icon } from "../components/Icon";
import { useBoardPanels } from "./BoardPanels";

/** A round button in the board's lower right corner that opens the archive panel; hidden while a side panel is open. */
export function ArchiveButton() {
  const { archiveOrigin, isActivityOpen, setArchiveOrigin } = useBoardPanels();
  if (archiveOrigin || isActivityOpen) return null;
  return (
    <button className="archive-button" onClick={() => setArchiveOrigin("button")} aria-label="Open the archive" title="Open the archive">
      <Icon name="archive" size={18} />
    </button>
  );
}
