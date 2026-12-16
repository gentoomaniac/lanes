import { Dialog, DialogHeader } from "../components/Dialog";
import { LinkTypeEditor } from "../components/LinkTypeEditor";
import { useBoard } from "./BoardContext";
import { LabelList } from "./LabelList";
import { ActivitySection } from "./settings/ActivitySection";
import { ArchiveSection } from "./settings/ArchiveSection";
import { BackgroundSection } from "./settings/BackgroundSection";
import { DangerSection } from "./settings/DangerSection";
import { OwnerSection } from "./settings/OwnerSection";
import { PeopleSection, TeamsSection } from "./settings/PeopleSection";
import { SettingsSection } from "./settings/SettingsSection";
import "./board-settings.css";

/** `section` names the part to scroll to when the dialog opens. */
export function BoardSettings({ section, onClose }: { section?: "people"; onClose: () => void }) {
  const { view, canEdit } = useBoard();

  return (
    <Dialog title="Board settings" onClose={onClose} className="settings-dialog">
      <DialogHeader title="Board settings" onClose={onClose} />
      <div className="dialog-body stack">
        {canEdit && <BackgroundSection />}
        <OwnerSection />
        <PeopleSection isScrolledTo={section === "people"} />
        <TeamsSection />

        <SettingsSection title="Labels">
          <LabelList />
        </SettingsSection>

        {canEdit && (
          <SettingsSection title="Link types of this board">
            <p className="hint">Only cards of this board can be linked with these. The global types are set by instance admins.</p>
            <LinkTypeEditor boardId={view.board.id} />
          </SettingsSection>
        )}

        <ArchiveSection onClose={onClose} />
        <ActivitySection onClose={onClose} />
        {view.my_role !== "reader" && <DangerSection />}
      </div>
    </Dialog>
  );
}
