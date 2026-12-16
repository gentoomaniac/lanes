import { ActivityPanel } from "./ActivityPanel";
import { ArchivePanel } from "./ArchivePanel";
import { useBoard } from "./BoardContext";
import { useBoardPanels } from "./BoardPanels";

/** The side panel that is open, if any. */
export function OpenSidePanel() {
  const { view } = useBoard();
  const { archiveOrigin, isActivityOpen } = useBoardPanels();
  if (archiveOrigin) return <ArchivePanel />;
  return isActivityOpen && view.can_see_activity ? <ActivityPanel /> : null;
}
